package scheduler

import (
	"context"
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/google/uuid"
)

var nowFunc = time.Now

// SchedulerAdapter wraps gocron.Scheduler with a small interface surface.
type SchedulerAdapter interface {
	NewJob(job gocron.JobDefinition, task gocron.Task, options ...gocron.JobOption) (gocron.Job, error)
	Start()
	Shutdown() error
	Jobs() []gocron.Job
}

type gocronSchedulerAdapter struct {
	s gocron.Scheduler
}

func (a gocronSchedulerAdapter) NewJob(job gocron.JobDefinition, task gocron.Task, options ...gocron.JobOption) (gocron.Job, error) {
	return a.s.NewJob(job, task, options...)
}

func (a gocronSchedulerAdapter) Start() { a.s.Start() }

func (a gocronSchedulerAdapter) Shutdown() error { return a.s.Shutdown() }

func (a gocronSchedulerAdapter) Jobs() []gocron.Job { return a.s.Jobs() }

// JobBuilder configures one fluent job registration. Continue the builder
// returned by the entry point. Do not configure the same builder concurrently.
type JobBuilder struct {
	scheduler         SchedulerAdapter
	state             *runtimeState
	template          bool
	timezone          string
	name              string
	err               error
	duration          *time.Duration
	cronExpr          string
	withoutOverlap    bool
	retainState       bool
	lastJob           gocron.Job
	distributedLocker gocron.Locker
	envs              []string
	whenFunc          func() bool
	runFilters        []func(time.Time) bool
	runChecks         []func(context.Context) (bool, error)
	occurrence        *occurrencePolicy
	skipFunc          func() bool
	extraTags         []string
	targetKind        jobTargetKind
	commandTarget     string
	commandArgs       []string
	commandRunner     CommandRunner
	now               func() time.Time
	hooks             taskHooks
}

type taskHooks struct {
	Before    func(context.Context)
	After     func(context.Context)
	OnSuccess func(context.Context)
	OnFailure func(context.Context, error)
}

func newJobBuilder(s SchedulerAdapter) *JobBuilder {
	return newJobBuilderWithState(s, nil)
}

func newJobBuilderWithState(s SchedulerAdapter, state *runtimeState) *JobBuilder {
	if state == nil {
		state = newRuntimeState()
	}
	runner, now := state.jobDefaults()
	return &JobBuilder{
		scheduler:     s,
		state:         state,
		targetKind:    jobTargetFunction,
		commandRunner: runner,
		now:           now,
	}
}

// NewJobBuilder creates a builder for a caller-owned scheduler adapter.
// Example: register a job on a caller-owned scheduler
//
//	native, err := gocron.NewScheduler()
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	defer native.Shutdown()
//
//	job := scheduler.NewJobBuilder(native).EveryMinute().Do(func(context.Context) error { return nil })
//	if err := job.Error(); err != nil {
//		fmt.Println(err)
//		return
//	}
//	native.Start()
func NewJobBuilder(s SchedulerAdapter) *JobBuilder {
	return newJobBuilder(s)
}

// forJob isolates fluent chains that start from the scheduler's embedded builder.
func (j *JobBuilder) forJob() *JobBuilder {
	if !j.template {
		return j
	}
	return newJobBuilderWithState(j.scheduler, j.state)
}

type jobScheduleKind string

const (
	jobScheduleCron     jobScheduleKind = "cron"
	jobScheduleInterval jobScheduleKind = "interval"
	jobScheduleUnknown  jobScheduleKind = "unknown"
)

type jobTargetKind string

const (
	jobTargetFunction jobTargetKind = "function"
	jobTargetCommand  jobTargetKind = "command"
	jobTargetExec     jobTargetKind = "exec"
)

// RetainState allows the job to retain its state after execution.
// @group State management
//
// Example: reuse interval configuration for multiple jobs
//
//	builder := scheduler.New().EverySecond().RetainState()
//	builder.Do(func(context.Context) error { return nil })
//	builder.Do(func(context.Context) error { return nil })
func (j *JobBuilder) RetainState() *JobBuilder {
	j = j.forJob()
	j.retainState = true
	return j
}

// buildTags constructs tags for the job based on its configuration.
func (j *JobBuilder) buildTags(jobName string) []string {
	var tags []string

	// Always include environment
	currentEnv := getEnv("APP_ENV", "local")
	tags = append(tags, "env="+currentEnv)

	// Interval / cron info
	if j.cronExpr != "" {
		tags = append(tags, "cron="+j.cronExpr)
	}
	if j.duration != nil {
		tags = append(tags, "interval="+j.duration.String())
	}

	// Job name
	if jobName != "" {
		tags = append(tags, "name="+jobName)
	}

	// Args/flags provided via Command/Exec.
	if len(j.extraTags) > 0 {
		tags = append(tags, j.extraTags...)
	}

	return tags
}

// Do schedules the job with the provided task function.
// @group Triggers
//
// Example: create a named cron job
//
//	scheduler.New().Name("cleanup").Cron("0 0 * * *").Do(func(context.Context) error { return nil })
func (j *JobBuilder) Do(task func(context.Context) error) *JobBuilder {
	j = j.forJob()
	return j.doWithRunner(task)
}

func (j *JobBuilder) doWithRunner(task func(context.Context) error) *JobBuilder {
	j.lastJob = nil
	if j.err != nil {
		return j
	}

	if task == nil {
		j.err = fmt.Errorf("scheduler: task is required")
		return j
	}

	if j.targetKind == "" {
		j.targetKind = jobTargetFunction
	}

	if len(j.envs) > 0 {
		current := getEnv("APP_ENV", "local")
		matched := false
		for _, e := range j.envs {
			if e == current {
				matched = true
				break
			}
		}
		if !matched {
			return j // skip scheduling this job in non-matching environment
		}
	}

	if j.whenFunc != nil && !j.whenFunc() || j.skipFunc != nil && j.skipFunc() {
		return j
	}

	location, err := j.location()
	if err != nil {
		j.err = err
		return j
	}

	kind, expression := j.describeSchedule()
	var definition gocron.JobDefinition
	switch kind {
	case jobScheduleCron:
		definition = gocron.CronJob(expression, true)
	case jobScheduleInterval:
		definition = gocron.DurationJob(*j.duration)
	default:
		j.err = fmt.Errorf("no job defined before calling Do")
		return j
	}

	id := uuid.New()
	name := j.name
	if j.occurrence != nil && name == "" {
		j.err = fmt.Errorf("scheduler: OncePerOccurrence requires an explicit job name")
		return j
	}
	if name == "" {
		name = j.commandTarget
	}
	tags := j.buildTags(name)
	options := j.jobOptions(tags, name)
	meta := j.jobMetadata(id, name, tags, task)
	name = meta.Name
	if name == "" {
		name = meta.Handler
	}
	// Captured identity is available even if a start-immediately job runs before NewJob returns.
	run := &scheduledRun{
		id: id, name: name, targetKind: meta.TargetKind,
		state: j.state, task: task, hooks: j.hooks,
		filters: slices.Clone(j.runFilters), checks: slices.Clone(j.runChecks), occurrence: j.occurrence,
		now: j.now, location: location,
		withoutOverlap: j.withoutOverlap, locker: j.distributedLocker, options: options,
	}

	nativeTask := func(ctx context.Context) error { return run.execute(ctx, false) }
	if run.locker != nil && meta.Name == "" {
		run.locker = withHandlerLockName(run.locker, nativeTask, task)
	}
	identifier := gocron.WithIdentifier(id)
	if run.location == nil {
		run.location = time.Local
		if len(run.filters) > 0 {
			identifier = withRegistrationTime(identifier, func(now time.Time) {
				run.location = now.Location()
			})
		}
	}
	opts := append(slices.Clone(options), identifier)
	if run.locker != nil {
		opts = append(opts, gocron.WithDistributedJobLocker(LockerFunc(func(ctx context.Context, name string) (gocron.Lock, error) {
			lock, err := run.locker.Lock(ctx, name)
			if err != nil {
				run.skipWithError(ctx, JobSkipLock, err)
			}
			return lock, err
		})))
	}
	if kind == jobScheduleCron {
		if monthEnd := newMonthEndCron(expression, location); monthEnd != nil {
			opts = append(opts, gocron.WithCronImplementation(monthEnd))
		}
	}
	// Publish the policy before the native registration can invoke observers.
	j.state.setRun(run)
	job, err := j.state.register(j.scheduler, definition, gocron.NewTask(nativeTask), opts...)
	if err != nil {
		j.state.removeRun(id)
		if kind == jobScheduleCron {
			err = fmt.Errorf("failed to create job with cron expression %q: %w", expression, err)
		}
		j.err = err
		return j
	}

	j.lastJob = job
	j.state.setMetadata(run, j.jobMetadata(job.ID(), job.Name(), job.Tags(), task))

	// Graceful reset unless .RetainState() was called
	if !j.retainState {
		j.resetState()
	} else {
		j.retainState = false // reset after honoring once
		j.commandTarget = ""
		j.commandArgs = nil
		j.extraTags = nil
		j.targetKind = jobTargetFunction
	}

	return j
}

// jobOptions builds the registration policy reused by a manual invocation.
func (j *JobBuilder) jobOptions(tags []string, name string) []gocron.JobOption {
	options := []gocron.JobOption{gocron.WithTags(tags...)}
	if j.withoutOverlap {
		options = append(options, gocron.WithSingletonMode(gocron.LimitModeReschedule))
	}
	if name != "" {
		options = append(options, gocron.WithName(name))
	}
	return options
}

// resetState clears options that belong to one registration.
func (j *JobBuilder) resetState() {
	j.duration = nil
	j.cronExpr = ""
	j.withoutOverlap = false
	j.distributedLocker = nil
	j.envs = nil
	j.runFilters = nil
	j.runChecks = nil
	j.occurrence = nil
	j.timezone = ""
	j.extraTags = nil
	j.whenFunc = nil
	j.skipFunc = nil
	j.commandTarget = ""
	j.commandArgs = nil
	j.targetKind = jobTargetFunction
	j.name = ""
	j.hooks = taskHooks{}
}

// WithoutOverlapping ensures the job does not run concurrently.
// @group Concurrency
//
// Example: prevent overlapping runs of a slow task
//
//	scheduler.New().
//		WithoutOverlapping().
//		EveryFiveSeconds().
//		Do(func(context.Context) error { time.Sleep(7 * time.Second); return nil })
func (j *JobBuilder) WithoutOverlapping() *JobBuilder {
	j = j.forJob()
	j.withoutOverlap = true
	return j
}

// Error returns the error if any occurred during job scheduling.
// @group Diagnostics
//
// Example: validate a malformed schedule
//
//	builder := scheduler.New().DailyAt("bad")
//	fmt.Println(builder.Error())
//	// Output: invalid DailyAt time format: invalid time format (expected HH:MM): "bad"
func (j *JobBuilder) Error() error {
	return j.err
}

// Cron sets the cron expression for the job.
// A leading TZ or CRON_TZ directive takes precedence over Timezone.
// @group Triggers
//
// Example: configure a cron expression
//
//	builder := scheduler.New().Cron("15 3 * * *")
//	fmt.Println(builder.CronExpr())
//	// Output: 15 3 * * *
func (j *JobBuilder) Cron(expr string) *JobBuilder {
	j = j.forJob()
	j.cronExpr = expr
	j.duration = nil
	return j
}

// every sets the duration for the job to run at regular intervals.
// @group Intervals
//
// Example: build a duration interval
//
//	_ = scheduler.New().Every(5).Seconds()
//	_ = time.Second
func (j *JobBuilder) every(duration time.Duration) *JobBuilder {
	j = j.forJob()
	j.duration = &duration
	j.cronExpr = ""
	return j
}

// Every schedules a job to run every X seconds, minutes, or hours.
// @group Intervals
//
// Example: fluently choose an interval
//
//	scheduler.New().Every(10).Minutes()
func (j *JobBuilder) Every(duration int) *FluentEvery {
	j = j.forJob()
	return &FluentEvery{
		base:     j,
		interval: duration,
	}
}

// FluentEvery is a wrapper for scheduling jobs at regular intervals.
type FluentEvery struct {
	interval int
	base     *JobBuilder
}

// Seconds schedules the job to run every X seconds.
// @group Intervals
//
// Example: run a task every few seconds
//
//	scheduler.New().Every(3).Seconds().Do(func(context.Context) error { return nil })
func (fe *FluentEvery) Seconds() *JobBuilder {
	return fe.everyUnit(time.Second)
}

// Minutes schedules the job to run every X minutes.
// @group Intervals
//
// Example: chain a minute-based interval
//
//	scheduler.New().Every(15).Minutes()
func (fe *FluentEvery) Minutes() *JobBuilder {
	return fe.everyUnit(time.Minute)
}

// Hours schedules the job to run every X hours.
// @group Intervals
//
// Example: build an hourly cadence
//
//	scheduler.New().Every(6).Hours()
func (fe *FluentEvery) Hours() *JobBuilder {
	return fe.everyUnit(time.Hour)
}

// everyUnit rejects counts that cannot be represented as a time.Duration.
func (fe *FluentEvery) everyUnit(unit time.Duration) *JobBuilder {
	count := int64(fe.interval)
	if count < math.MinInt64/int64(unit) || count > math.MaxInt64/int64(unit) {
		fe.base.err = fmt.Errorf("schedule interval %d × %s exceeds the duration range", count, unit)
		return fe.base
	}
	return fe.base.every(time.Duration(count) * unit)
}

// Timezone sets the zone used by this job’s cron expression and calendar filters.
// An invalid zone produces a registration error.
// @group Configuration
//
// Example: tag jobs with a timezone
//
//	scheduler.New().Timezone("America/New_York").Daily()
func (j *JobBuilder) Timezone(zone string) *JobBuilder {
	j = j.forJob()
	j.timezone = zone
	return j
}

// WithCommandRunner sets the default runner when called on Scheduler.
// Call it on a job builder to override the runner for that registration.
// @group Configuration
//
// Example: configure a runner for command jobs
//
//	schedule := scheduler.New()
//	defer schedule.Stop()
//	schedule.WithCommandRunner(scheduler.CommandRunnerFunc(func(_ context.Context, exe string, args []string) error {
//		fmt.Println(exe, args)
//		return nil
//	}))
func (j *JobBuilder) WithCommandRunner(r CommandRunner) *JobBuilder {
	if r != nil {
		if j.template {
			j.state.setCommandRunner(r)
		} else {
			j.commandRunner = r
		}
	}
	return j.forJob()
}

// WithNowFunc sets the default calendar clock when called on Scheduler.
// Call it on a job builder to override the calendar clock for that registration.
// @group Configuration
//
// Example: freeze time for predicates
//
//	fixed := func() time.Time { return time.Unix(0, 0) }
//	scheduler.New().WithNowFunc(fixed)
func (j *JobBuilder) WithNowFunc(fn func() time.Time) *JobBuilder {
	if fn != nil {
		if j.template {
			j.state.setNowFunc(fn)
		} else {
			j.now = fn
		}
	}
	return j.forJob()
}

// DaysOfMonth schedules the job to run on specific days of the month at a given time.
// @group Calendar
//
// Example: run on the 5th and 20th of each month
//
//	scheduler.New().DaysOfMonth([]int{5, 20}, "07:15")
func (j *JobBuilder) DaysOfMonth(days []int, hm string) *JobBuilder {
	j = j.forJob()
	hour, minute, err := parseHourMinute(hm)
	if err != nil {
		j.err = fmt.Errorf("invalid DaysOfMonth time format: %w", err)
		return j
	}
	var parts []string
	for _, d := range days {
		parts = append(parts, strconv.Itoa(d))
	}
	return j.Cron(fmt.Sprintf("%d %d %s * *", minute, hour, strings.Join(parts, ",")))
}

// CronExpr returns the cron expression string configured for this job.
// @group Diagnostics
//
// Example: inspect the stored cron expression
//
//	builder := scheduler.New().Cron("0 9 * * *")
//	fmt.Println(builder.CronExpr())
//	// Output: 0 9 * * *
func (j *JobBuilder) CronExpr() string {
	return j.cronExpr
}

// Job returns the last scheduled gocron.Job instance, if available.
// @group Diagnostics
//
// Example: capture the last job handle
//
//	b := scheduler.New().EverySecond().Do(func(context.Context) error { return nil })
//	fmt.Println(b.Job() != nil)
//	// Output: true
func (j *JobBuilder) Job() gocron.Job {
	return j.lastJob
}

// WithoutOverlappingWithLocker prevents concurrent runs while the shared lease is held.
// Give the job the same explicit name on each scheduler instance. An unnamed
// function job defaults to its handler identity unless a native name is configured.
// A nil locker fails registration. Use WithoutOverlapping for in-process protection.
// @group Concurrency
//
// Example: use a distributed locker
//
//	locker := scheduler.LockerFunc(func(ctx context.Context, key string) (gocron.Lock, error) {
//		return scheduler.LockFunc(func(context.Context) error { return nil }), nil
//	})
//
//	scheduler.New().
//		Name("reports:generate").
//		WithoutOverlappingWithLocker(locker).
//		EveryMinute().
//		Do(func(context.Context) error { return nil })
func (j *JobBuilder) WithoutOverlappingWithLocker(locker gocron.Locker) *JobBuilder {
	j = j.forJob()
	if locker == nil {
		j.err = gocron.ErrWithDistributedJobLockerNil
		return j
	}
	j.withoutOverlap = true
	j.distributedLocker = locker
	return j
}

// RunIf evaluates a condition before each invocation, including manual runs.
// Every condition must succeed. Return an error to skip the run and report the failure.
// Conditions must be safe for concurrent use if the job allows overlapping runs.
// @group Filters
//
// Example: check application readiness for every run
//
//	schedule := scheduler.New()
//	defer schedule.Stop()
//	schedule.EveryMinute().RunIf(func(ctx context.Context) (bool, error) {
//		_, err := os.Stat("reports.csv")
//		if os.IsNotExist(err) {
//			return false, nil
//		}
//		return err == nil, err
//	}).Do(func(context.Context) error { return nil })
func (j *JobBuilder) RunIf(check func(context.Context) (bool, error)) *JobBuilder {
	j = j.forJob()
	if check == nil {
		j.err = fmt.Errorf("scheduler: RunIf requires a condition")
		return j
	}
	j.runChecks = append(j.runChecks, check)
	return j
}

// OncePerOccurrence keeps one claim for a named job and caller-supplied occurrence ID.
// All replicas must return the same ID for the same logical occurrence and share the store.
// Retain claims longer than the maximum duplicate arrival window. Manual admin runs bypass claims.
// @group Concurrency
//
// Example: claim a daily reporting period
//
//	schedule := scheduler.New()
//	defer schedule.Stop()
//	store := cache.NewMemoryStore(context.Background())
//	job := schedule.DailyAt("09:00").Timezone("UTC").Name("reports:daily").
//		OncePerOccurrence(store, 48*time.Hour, func(context.Context) (string, error) {
//			// Use the reporting date in UTC as the occurrence ID.
//			return time.Now().UTC().Format(time.DateOnly), nil
//		}).Do(func(context.Context) error { return nil })
//	if err := job.Error(); err != nil {
//		fmt.Println(err)
//	}
func (j *JobBuilder) OncePerOccurrence(store OccurrenceStore, ttl time.Duration, key func(context.Context) (string, error)) *JobBuilder {
	j = j.forJob()
	if store == nil || ttl <= 0 || key == nil {
		j.err = fmt.Errorf("scheduler: occurrence store, positive TTL, and ID function are required")
		return j
	}
	if isNullCache(store) {
		j.err = fmt.Errorf("scheduler: the null cache cannot retain occurrence claims")
		return j
	}
	j.occurrence = &occurrencePolicy{store: store, ttl: ttl, key: key}
	return j
}

// Environments restricts job registration to specific environment names (e.g. "production", "staging").
// @group Filters
//
// Example: only register in production
//
//	scheduler.New().Environments("production").Daily()
func (j *JobBuilder) Environments(envs ...string) *JobBuilder {
	j = j.forJob()
	j.envs = slices.Clone(envs)
	return j
}

// When registers the job only if the condition returns true at registration.
// @group Filters
//
// Example: guard scheduling with a flag
//
//	flag := true
//	scheduler.New().When(func() bool { return flag }).Daily()
func (j *JobBuilder) When(fn func() bool) *JobBuilder {
	j = j.forJob()
	j.addWhen(fn)
	return j
}

// Skip suppresses registration if the condition returns true at registration.
// @group Filters
//
// Example: suppress jobs based on a switch
//
//	enabled := false
//	scheduler.New().Skip(func() bool { return !enabled }).Daily()
func (j *JobBuilder) Skip(fn func() bool) *JobBuilder {
	j = j.forJob()
	j.addSkip(fn)
	return j
}

// Name sets the job name used in diagnostics and as the distributed lock key.
// Command and Exec default to the command or executable name.
// @group Metadata
//
// Example: label a job for logging
//
//	scheduler.New().Name("cache:refresh").HourlyAt(15)
func (j *JobBuilder) Name(name string) *JobBuilder {
	j = j.forJob()
	j.name = name
	return j
}

// RunInBackground is retained for source compatibility. The scheduler already
// runs tasks asynchronously and tracks them through completion for shutdown and locks.
// @group Execution
//
// Example: schedule a command
//
//	scheduler.New().RunInBackground().DailyAt("03:00").Command("reports:generate")
func (j *JobBuilder) RunInBackground() *JobBuilder {
	return j.forJob()
}

// Before sets a hook to run before task execution.
// @group Hooks
//
// Example: add a before hook
//
//	scheduler.New().Before(func(context.Context) {}).Daily()
func (j *JobBuilder) Before(fn func(context.Context)) *JobBuilder {
	j = j.forJob()
	j.hooks.Before = fn
	return j
}

// After sets a hook to run after task execution.
// @group Hooks
//
// Example: add an after hook
//
//	scheduler.New().After(func(context.Context) {}).Daily()
func (j *JobBuilder) After(fn func(context.Context)) *JobBuilder {
	j = j.forJob()
	j.hooks.After = fn
	return j
}

// OnSuccess sets a hook to run after successful task execution.
// @group Hooks
//
// Example: record success
//
//	scheduler.New().OnSuccess(func(context.Context) {}).Daily()
func (j *JobBuilder) OnSuccess(fn func(context.Context)) *JobBuilder {
	j = j.forJob()
	j.hooks.OnSuccess = fn
	return j
}

// OnFailure sets a hook to run after failed task execution.
// @group Hooks
//
// Example: record failures
//
//	scheduler.New().OnFailure(func(context.Context, error) {}).Daily()
func (j *JobBuilder) OnFailure(fn func(context.Context, error)) *JobBuilder {
	j = j.forJob()
	j.hooks.OnFailure = fn
	return j
}

func (j *JobBuilder) addWhen(fn func() bool) {
	if fn == nil {
		return
	}
	if j.whenFunc == nil {
		j.whenFunc = fn
		return
	}
	prev := j.whenFunc
	j.whenFunc = func() bool {
		return prev() && fn()
	}
}

func (j *JobBuilder) addSkip(fn func() bool) {
	if fn == nil {
		return
	}
	if j.skipFunc == nil {
		j.skipFunc = fn
		return
	}
	prev := j.skipFunc
	j.skipFunc = func() bool {
		return prev() || fn()
	}
}

// PauseAll pauses execution for all scheduled jobs without removing them.
// This is universal across Do, Command, and Exec jobs.
// RunNow calls are skipped while pause is active.
// @group Runtime control
//
// Example: pause all jobs
//
//	s := scheduler.New()
//	_ = s.PauseAll()
func (j *JobBuilder) PauseAll() error {
	if j.state == nil {
		j.state = newRuntimeState()
	}
	return j.state.setGlobalPause(true)
}

// ResumeAll resumes execution for all paused jobs.
// @group Runtime control
//
// Example: resume all jobs
//
//	s := scheduler.New()
//	_ = s.ResumeAll()
func (j *JobBuilder) ResumeAll() error {
	if j.state == nil {
		j.state = newRuntimeState()
	}
	return j.state.setGlobalPause(false)
}

// PauseJob pauses execution for a specific scheduled job.
// RunNow calls for that job are skipped while paused.
// @group Runtime control
//
// Example: pause one job by ID
//
//	s := scheduler.New()
//	b := s.EverySecond().Name("heartbeat").Do(func(context.Context) error { return nil })
//	_ = s.PauseJob(b.Job().ID())
func (j *JobBuilder) PauseJob(id uuid.UUID) error {
	if j.state == nil {
		j.state = newRuntimeState()
	}
	j.state.pauseJob(id)
	return nil
}

// ResumeJob resumes a paused job by ID.
// @group Runtime control
//
// Example: resume one job by ID
//
//	s := scheduler.New()
//	b := s.EverySecond().Name("heartbeat").Do(func(context.Context) error { return nil })
//	_ = s.ResumeJob(b.Job().ID())
func (j *JobBuilder) ResumeJob(id uuid.UUID) error {
	if j.state == nil {
		j.state = newRuntimeState()
	}
	j.state.resumeJob(id)
	return nil
}

// IsPausedAll reports whether global pause is enabled.
// @group Runtime control
// Example: inspect the global pause
//
//	schedule := scheduler.New()
//	defer schedule.Stop()
//	if err := schedule.PauseAll(); err != nil {
//		fmt.Println(err)
//		return
//	}
//	fmt.Println(schedule.IsPausedAll())
//	// Output: true
func (j *JobBuilder) IsPausedAll() bool {
	if j.state == nil {
		return false
	}
	return j.state.isPausedAll()
}

// IsJobPaused reports whether a specific job is paused.
// @group Runtime control
// Example: inspect one schedule's pause
//
//	schedule := scheduler.New()
//	defer schedule.Stop()
//	job := schedule.EveryMinute().Name("reports:generate").Do(func(context.Context) error { return nil })
//	if err := job.Error(); err != nil {
//		fmt.Println(err)
//		return
//	}
//	id := job.Job().ID()
//	if err := schedule.PauseJob(id); err != nil {
//		fmt.Println(err)
//		return
//	}
//	fmt.Println(schedule.IsJobPaused(id))
//	// Output: true
func (j *JobBuilder) IsJobPaused(id uuid.UUID) bool {
	if j.state == nil {
		return false
	}
	return j.state.isJobPaused(id)
}

// Observe registers a lifecycle observer for all scheduled jobs.
// Events are emitted consistently across Do, Command, and Exec jobs.
// @group Runtime control
//
// Example: observe paused-skip events
//
//	s := scheduler.New()
//	s.Observe(scheduler.JobObserverFunc(func(ctx context.Context, event scheduler.JobEvent) {
//		if event.Type == scheduler.JobSkipped && event.Reason == "paused" {
//			fmt.Println("skipped: paused")
//		}
//	}))
func (j *JobBuilder) Observe(observer JobObserver) *JobBuilder {
	if j.state == nil {
		j.state = newRuntimeState()
	}
	j.state.addObserver(observer)
	return j
}

// cronTimezone reads the optional leading timezone directive before native parsing.
func cronTimezone(expression string) (zone string, explicit bool, complete bool) {
	fields := strings.Fields(expression)
	if len(fields) == 0 {
		return "", false, false
	}
	prefix, zone, found := strings.Cut(fields[0], "=")
	explicit = found && (prefix == "CRON_TZ" || prefix == "TZ")
	return zone, explicit, len(fields) > 1
}

// location resolves explicit timezones. A nil location selects the scheduler default.
func (j *JobBuilder) location() (*time.Location, error) {
	zone := j.timezone
	if value, explicit, complete := cronTimezone(j.cronExpr); explicit {
		if value == "" || !complete {
			return nil, fmt.Errorf("%w: a timezone directive requires a zone and a cron expression", gocron.ErrCronJobParse)
		}
		zone = value
	}
	if zone == "" {
		return nil, nil
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		if j.cronExpr != "" {
			err = fmt.Errorf("%w: %w", gocron.ErrCronJobParse, err)
		}
		return nil, fmt.Errorf("invalid schedule timezone %q: %w", zone, err)
	}
	return loc, nil
}

// withRegistrationTime captures the native scheduler's local time before a job
// can run. The generic parameter keeps gocron's private job type out of our code.
func withRegistrationTime[J any, O ~func(*J, time.Time) error](option O, capture func(time.Time)) O {
	return func(job *J, now time.Time) error {
		capture(now)
		return option(job, now)
	}
}

func getEnv(key, def string) string {
	val := os.Getenv(key)
	if val == "" {
		return def
	}
	return val
}

// parseHourMinute parses a string in the format "HH:MM" and returns the hour and minute as integers.
func parseHourMinute(hm string) (int, int, error) {
	parts := strings.Split(hm, ":")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("invalid time format (expected HH:MM): %q", hm)
	}
	hour, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil {
		return 0, 0, fmt.Errorf("invalid hour: %w", err)
	}
	minute, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil {
		return 0, 0, fmt.Errorf("invalid minute: %w", err)
	}
	if hour < 0 || hour > 23 {
		return 0, 0, fmt.Errorf("hour must be between 0 and 23, got %d", hour)
	}
	if minute < 0 || minute > 59 {
		return 0, 0, fmt.Errorf("minute must be between 0 and 59, got %d", minute)
	}
	return hour, minute, nil
}
