package scheduler

import (
	"context"
	"fmt"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/google/uuid"
)

// Scheduler is a high-level facade that owns a gocron scheduler instance.
// It starts automatically. Each fluent registration starts a new builder.
// Continue the returned chain to configure a job and inspect its registration result.
type Scheduler struct {
	*JobBuilder
	s gocron.Scheduler
}

// New creates and starts a scheduler facade.
// It panics only if gocron scheduler construction fails.
// @group Construction
//
// Example: create scheduler and run a simple interval job
//
//	s := scheduler.New()
//	defer s.Stop()
//	s.Every(15).Seconds().Do(func(context.Context) error { return nil })
func New(options ...gocron.SchedulerOption) *Scheduler {
	s, err := NewWithError(options...)
	if err != nil {
		panic(fmt.Sprintf("scheduler.New failed: %v", err))
	}
	return s
}

// NewWithError creates and starts a scheduler facade and returns setup errors.
// @group Construction
//
// Example: construct with explicit error handling
//
//	s, err := scheduler.NewWithError()
//	if err != nil {
//		fmt.Fprintln(os.Stderr, err)
//		return
//	}
//	defer s.Stop()
func NewWithError(options ...gocron.SchedulerOption) (*Scheduler, error) {
	s, err := gocron.NewScheduler(options...)
	if err != nil {
		return nil, err
	}
	s.Start()
	state := newRuntimeState()
	builder := newJobBuilderWithState(s, state)
	builder.template = true
	return &Scheduler{
		JobBuilder: builder,
		s:          s,
	}, nil
}

// Stop gracefully shuts down the scheduler.
// @group Lifecycle
//
// Example: stop the scheduler
//
//	s := scheduler.New()
//	_ = s.Stop()
func (s *Scheduler) Stop() error {
	return s.Shutdown()
}

// Start starts the underlying scheduler.
// @group Lifecycle
//
// Example: manually start (auto-started by New/NewWithError)
//
//	s := scheduler.New()
//	s.Start()
func (s *Scheduler) Start() {
	s.s.Start()
}

// Shutdown gracefully shuts down the underlying scheduler.
// @group Lifecycle
//
// Example: shutdown via underlying method name
//
//	s := scheduler.New()
//	_ = s.Shutdown()
func (s *Scheduler) Shutdown() error {
	s.state.stop()
	return s.s.Shutdown()
}

// Jobs returns scheduled jobs from the underlying scheduler.
// @group Diagnostics
// Example: list native job names
//
//	schedule := scheduler.New()
//	defer schedule.Stop()
//	job := schedule.EveryMinute().Name("reports:generate").Do(func(context.Context) error { return nil })
//	if err := job.Error(); err != nil {
//		fmt.Println(err)
//		return
//	}
//	for _, entry := range schedule.Jobs() {
//		fmt.Println(entry.Name())
//		// reports:generate
//	}
func (s *Scheduler) Jobs() []gocron.Job {
	jobs := s.s.Jobs()
	out := jobs[:0]
	for _, job := range jobs {
		if !isManualJob(job) {
			out = append(out, job)
		}
	}
	return out
}

// Every starts a new registration for an interval job.
func (s *Scheduler) Every(interval int) *FluentEvery {
	return s.newJobBuilder().Every(interval)
}

// EveryDuration schedules a duration-based interval job builder.
// @group Intervals
// Example: schedule a polling interval
//
//	schedule := scheduler.New()
//	defer schedule.Stop()
//	job := schedule.EveryDuration(90 * time.Second).Do(func(context.Context) error { return nil })
//	if err := job.Error(); err != nil {
//		fmt.Println(err)
//	}
func (s *Scheduler) EveryDuration(interval time.Duration) *JobBuilder {
	return s.newJobBuilder().every(interval)
}

// Cron starts a new registration for a cron job.
func (s *Scheduler) Cron(expr string) *JobBuilder {
	return s.newJobBuilder().Cron(expr)
}

// GocronScheduler exposes the native scheduler API for advanced integration.
// A job replaced through Update becomes a native job and loses its fluent execution policy.
// @group Interop
// Example: inspect the native scheduler queue
//
//	schedule := scheduler.New()
//	defer schedule.Stop()
//	native := schedule.GocronScheduler()
//	fmt.Println(native.JobsWaitingInQueue())
//	// 0
func (s *Scheduler) GocronScheduler() gocron.Scheduler {
	return schedulerInterop{Scheduler: s.s, builder: s.JobBuilder}
}

// schedulerInterop clears fluent state when callers directly replace or remove native jobs.
type schedulerInterop struct {
	gocron.Scheduler
	builder *JobBuilder
}

// Shutdown cancels any unadmitted manual requests before the native scheduler closes.
func (s schedulerInterop) Shutdown() error {
	s.builder.state.stop()
	return s.Scheduler.Shutdown()
}

// ShutdownWithContext applies the same cleanup to deadline-bound shutdowns.
func (s schedulerInterop) ShutdownWithContext(ctx context.Context) error {
	s.builder.state.stop()
	return s.Scheduler.ShutdownWithContext(ctx)
}

// NewJob registers directly with gocron while enforcing the facade's shutdown contract.
func (s schedulerInterop) NewJob(definition gocron.JobDefinition, task gocron.Task, options ...gocron.JobOption) (gocron.Job, error) {
	return s.builder.state.register(s.Scheduler, definition, task, options...)
}

// Update discards the prior fluent policy only after native replacement succeeds.
func (s schedulerInterop) Update(id uuid.UUID, definition gocron.JobDefinition, task gocron.Task, options ...gocron.JobOption) (gocron.Job, error) {
	job, err := s.builder.state.checkRegistration(func() (gocron.Job, error) {
		return s.Scheduler.Update(id, definition, task, options...)
	})
	if err == nil {
		s.builder.state.removeRun(id)
	}
	return job, err
}

// RemoveJob releases the state owned by a successfully removed job.
func (s schedulerInterop) RemoveJob(id uuid.UUID) error {
	if err := s.Scheduler.RemoveJob(id); err != nil {
		return err
	}
	s.builder.state.removeRun(id)
	return nil
}

// RemoveByTags prunes fluent state after native bulk removal.
func (s schedulerInterop) RemoveByTags(tags ...string) {
	s.Scheduler.RemoveByTags(tags...)
	s.builder.JobMetadata()
}

// WithTaskContextDecorator sets the decorator for subsequent task invocations.
// The task keeps native cancellation and deadlines. Derive from the supplied
// context to carry existing values forward. Returning nil preserves it as is.
// Example: attach a value to each task context
//
//	schedule := scheduler.New()
//	defer schedule.Stop()
//	type contextKey string
//	const serviceKey contextKey = "service"
//	schedule.WithTaskContextDecorator(func(ctx context.Context) context.Context {
//		return context.WithValue(ctx, serviceKey, "reporting")
//	})
func (s *Scheduler) WithTaskContextDecorator(decorator func(context.Context) context.Context) *Scheduler {
	s.JobBuilder.state.setDecorator(decorator)
	return s
}

// WithPauseStore shares PauseAll and ResumeAll across replicas using store.
// Configure it before registering jobs. A nil store selects the in-process flag.
// If a shared flag cannot be read, recurring runs are skipped until it is readable.
// @group Runtime control
//
// Example: share a pause flag backed by Cache
//
//	store := cache.NewMemoryStore(context.Background())
//	pause, err := scheduler.NewCachePauseStore(store, "reporting", time.Hour)
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	schedule := scheduler.New().WithPauseStore(pause)
//	defer schedule.Stop()
//	if err := schedule.PauseAll(); err != nil {
//		fmt.Println(err)
//	}
func (s *Scheduler) WithPauseStore(store PauseStore) *Scheduler {
	s.state.setPauseStore(store)
	return s
}

// newJobBuilder creates an isolated job builder that shares runtime state.
func (s *Scheduler) newJobBuilder() *JobBuilder {
	return newJobBuilderWithState(s.s, s.JobBuilder.state)
}
