package scheduler

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/google/uuid"
	"github.com/jonboulle/clockwork"
	"github.com/stretchr/testify/require"
)

// receive waits for an execution checkpoint without depending on scheduler timing.
func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for scheduled work")
		var zero T
		return zero
	}
}

// TestCalendarFiltersEvaluateEachRun preserves jobs registered before their first eligible day.
func TestCalendarFiltersEvaluateEachRun(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	var now atomic.Int64
	now.Store(time.Date(2026, 12, 6, 23, 30, 0, 0, time.UTC).Unix())
	events := make(chan JobEvent, 4)
	s.Observe(JobObserverFunc(func(_ context.Context, event JobEvent) { events <- event }))
	builder := s.Timezone("UTC").WithNowFunc(func() time.Time { return time.Unix(now.Load(), 0) }).
		Weekdays().Between("23:00", "02:00").EveryMinute().Name("reports").
		Do(func(context.Context) error { return nil })
	require.NoError(t, builder.Error())
	job := builder.Job()
	require.NotNil(t, job)

	require.NoError(t, job.RunNow())
	skipped := receive(t, events)
	require.Equal(t, JobSkipped, skipped.Type)
	require.Equal(t, string(JobSkipCalendar), skipped.Reason)
	require.Equal(t, job.ID(), skipped.JobID)

	now.Store(time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC).Unix())
	require.NoError(t, job.RunNow())
	require.Equal(t, JobSkipped, receive(t, events).Type)

	now.Store(time.Date(2026, 12, 7, 23, 30, 0, 0, time.UTC).Unix())
	require.NoError(t, job.RunNow())
	started := receive(t, events)
	require.Equal(t, JobStarted, started.Type)
	require.Equal(t, 1, started.Attempt)
	require.Equal(t, JobSucceeded, receive(t, events).Type)
}

// TestRegistrationsDoNotShareBuilderOptions checks the promoted and explicit fluent entry points.
func TestRegistrationsDoNotShareBuilderOptions(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	first := s.Timezone("America/New_York").DailyAt("10:30").Command("report", "--format=csv")
	require.NoError(t, first.Error())
	second := s.DailyAt("03:00").Name("cleanup").Do(func(context.Context) error { return nil })
	require.NoError(t, second.Error())
	meta := s.JobMetadata()
	require.Equal(t, "CRON_TZ=America/New_York 30 10 * * *", meta[first.Job().ID()].Schedule)
	require.Equal(t, "0 3 * * *", meta[second.Job().ID()].Schedule)
	require.NotContains(t, meta[second.Job().ID()].Tags, `args="--format=csv"`)
	require.Error(t, s.DailyAt("invalid").Do(func(context.Context) error { return nil }).Error())
	require.NoError(t, s.EveryDuration(time.Hour).Do(func(context.Context) error { return nil }).Error())
	require.Error(t, s.EveryMinute().Do(nil).Error())
}

// TestExecCapturesArguments verifies caller and runner mutation cannot change a registered command.
func TestExecCapturesArguments(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	calls := make(chan []string, 2)
	args := []string{"original"}
	b := s.WithCommandRunner(CommandRunnerFunc(func(_ context.Context, _ string, args []string) error {
		calls <- slices.Clone(args)
		args[0] = "runner mutation"
		return nil
	})).EveryMinute().Exec("example", args...)
	require.NoError(t, b.Error())
	args[0] = "caller mutation"
	for range 2 {
		require.NoError(t, b.Job().RunNow())
		require.Equal(t, []string{"original"}, receive(t, calls))
	}
}

// TestManagedTaskGetsCancellation verifies shutdown reaches a running task and waits for its exit.
func TestManagedTaskGetsCancellation(t *testing.T) {
	s := New(gocron.WithStopTimeout(time.Second))
	started := make(chan struct{}, 1)
	exited := make(chan error, 1)
	b := s.EveryMinute().RunInBackground().Do(func(ctx context.Context) error {
		started <- struct{}{}
		select {
		case <-ctx.Done():
			exited <- ctx.Err()
		case <-time.After(2 * time.Second):
			exited <- errors.New("cancellation was not propagated")
		}
		return nil
	})
	require.NoError(t, b.Error())
	require.NoError(t, b.Job().RunNow())
	receive(t, started)
	require.NoError(t, s.Stop())
	require.ErrorIs(t, receive(t, exited), context.Canceled)
}

// TestBackgroundTaskHoldsDistributedLockUntilExit guards the compatibility option's execution lifetime.
func TestBackgroundTaskHoldsDistributedLockUntilExit(t *testing.T) {
	s := New()
	defer s.Stop()
	held := make(chan struct{}, 1)
	released := make(chan struct{}, 1)
	entered := make(chan struct{}, 1)
	locker := LockerFunc(func(context.Context, string) (gocron.Lock, error) {
		select {
		case held <- struct{}{}:
			return LockFunc(func(context.Context) error {
				<-held
				released <- struct{}{}
				return nil
			}), nil
		default:
			return nil, errLockNotAcquired
		}
	})
	b := s.EveryMinute().WithoutOverlappingWithLocker(locker).RunInBackground().Do(func(ctx context.Context) error {
		entered <- struct{}{}
		<-ctx.Done()
		return nil
	})
	require.NoError(t, b.Error())
	require.NoError(t, b.Job().RunNow())
	receive(t, entered)
	_, err := locker.Lock(context.Background(), "test")
	require.ErrorIs(t, err, errLockNotAcquired)
	require.NoError(t, b.Job().RunNow())
	require.NoError(t, s.Stop())
	receive(t, released)
	select {
	case <-entered:
		t.Fatal("overlapping invocation ran")
	default:
	}
}

// TestRestartTargetsOnlyOnePausedJob verifies manual dispatch through the real scheduler.
func TestRestartTargetsOnlyOnePausedJob(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	ran := make(chan uuid.UUID, 3)
	first := s.EveryMinute().Name("first").Do(func(context.Context) error { return nil })
	second := s.EveryMinute().Name("second").Do(func(context.Context) error { return nil })
	require.NoError(t, first.Error())
	require.NoError(t, second.Error())
	s.Observe(JobObserverFunc(func(_ context.Context, event JobEvent) {
		if event.Type == JobSucceeded {
			ran <- event.JobID
		}
	}))
	require.NoError(t, s.PauseAll())
	require.NoError(t, s.PauseJob(first.Job().ID()))
	require.NoError(t, s.Admin().RestartSchedule(first.Job().ID().String()))
	require.Equal(t, first.Job().ID(), receive(t, ran))
	require.True(t, s.IsPausedAll())
	require.True(t, s.IsJobPaused(first.Job().ID()))
	require.Len(t, s.Jobs(), 2)
	require.Eventually(t, func() bool { return len(s.GocronScheduler().Jobs()) == 2 }, time.Second, time.Millisecond)
	require.ErrorIs(t, s.Admin().RestartSchedule(uuid.NewString()), gocron.ErrJobNotFound)
}

// TestMetadataSnapshotsDoNotAliasOrRetainRemovedJobs exercises the public facade and gocron escape hatch.
func TestMetadataSnapshotsDoNotAliasOrRetainRemovedJobs(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	b := s.EveryMinute().Do(func(context.Context) error { return nil })
	require.NoError(t, b.Error())
	id := b.Job().ID()
	meta := s.JobMetadata()[id]
	meta.Tags[0] = "mutated"
	require.NotContains(t, s.JobMetadata()[id].Tags, "mutated")
	info := s.Admin().ListSchedules()
	info[0].Tags[0] = "also mutated"
	require.NotContains(t, s.Admin().ListSchedules()[0].Tags, "also mutated")
	require.NoError(t, s.GocronScheduler().RemoveJob(id))
	require.Empty(t, s.Admin().ListSchedules())
	require.Nil(t, s.JobBuilder.state.registeredRun(id))
}

// TestRestartPreservesNativeLock verifies the immediate invocation uses the original lock identity.
func TestRestartPreservesNativeLock(t *testing.T) {
	acquisitions := make(chan string, 1)
	unlocks := make(chan struct{}, 1)
	s := New(gocron.WithDistributedLocker(LockerFunc(func(_ context.Context, name string) (gocron.Lock, error) {
		acquisitions <- name
		return LockFunc(func(context.Context) error { unlocks <- struct{}{}; return nil }), nil
	})))
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	b := s.EveryMinute().Name("shared-report").Do(func(context.Context) error { return nil })
	require.NoError(t, b.Error())
	require.NoError(t, s.PauseAll())
	require.NoError(t, s.Admin().RestartSchedule(b.Job().ID().String()))
	require.Equal(t, "shared-report", receive(t, acquisitions))
	receive(t, unlocks)
	require.True(t, s.IsPausedAll())
}

// TestImmediateJobsHaveStableEventIdentity covers runs admitted while registering a job.
func TestImmediateJobsHaveStableEventIdentity(t *testing.T) {
	s := New(gocron.WithGlobalJobOptions(gocron.WithStartAt(gocron.WithStartImmediately())))
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	events := make(chan JobEvent, 2)
	s.Observe(JobObserverFunc(func(_ context.Context, event JobEvent) { events <- event }))
	b := s.EveryMinute().Name("immediate").Do(func(context.Context) error { return nil })
	require.NoError(t, b.Error())
	event := receive(t, events)
	require.Equal(t, JobStarted, event.Type)
	require.Equal(t, b.Job().ID(), event.JobID)
	require.Equal(t, "immediate", event.Name)
	require.Equal(t, "function", event.TargetKind)
}

// TestCalendarFiltersFollowSchedulerLocation verifies the trigger and filter share a timezone.
func TestCalendarFiltersFollowSchedulerLocation(t *testing.T) {
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	require.NoError(t, err)
	s := New(gocron.WithLocation(tokyo))
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	events := make(chan JobEvent, 2)
	s.Observe(JobObserverFunc(func(_ context.Context, event JobEvent) { events <- event }))
	// Sunday in UTC is already Monday at 08:30 in Tokyo.
	job := s.DailyAt("08:30").Weekdays().WithNowFunc(func() time.Time {
		return time.Date(2026, time.November, 29, 23, 30, 0, 0, time.UTC)
	}).Do(func(context.Context) error { return nil })
	require.NoError(t, job.Error())
	require.NoError(t, job.Job().RunNow())
	require.Equal(t, JobStarted, receive(t, events).Type)
}

// TestRestartReportsJobLockRejection verifies that the operator can observe a rejected run.
func TestRestartReportsJobLockRejection(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	events := make(chan JobEvent, 2)
	s.Observe(JobObserverFunc(func(_ context.Context, event JobEvent) { events <- event }))

	locked := errors.New("lock is held")
	locker := LockerFunc(func(context.Context, string) (gocron.Lock, error) {
		return nil, locked
	})
	job := s.EveryDuration(time.Hour).Name("reports").WithoutOverlappingWithLocker(locker).
		Do(func(context.Context) error { return nil })
	require.NoError(t, job.Error())
	require.NoError(t, s.Admin().RestartSchedule(job.Job().ID().String()))
	event := receive(t, events)
	require.Equal(t, job.Job().ID(), event.JobID)
	require.Equal(t, JobSkipped, event.Type)
	require.Equal(t, string(JobSkipLock), event.Reason)
	require.ErrorIs(t, event.Error, locked)
	require.Len(t, s.GocronScheduler().Jobs(), 1)
}

// TestRestartReportsAdmissionTimeout exercises a scheduler-level lock that rejects admission.
func TestRestartReportsAdmissionTimeout(t *testing.T) {
	locked := errors.New("scheduler lock is held")
	rejections := make(chan error, 2)
	s := New(
		gocron.WithDistributedLocker(LockerFunc(func(context.Context, string) (gocron.Lock, error) {
			return nil, locked
		})),
		gocron.WithGlobalJobOptions(gocron.WithEventListeners(gocron.AfterLockError(
			func(_ uuid.UUID, _ string, err error) { rejections <- err },
		))),
	)
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	events := make(chan JobEvent, 2)
	s.Observe(JobObserverFunc(func(_ context.Context, event JobEvent) { events <- event }))
	job := s.EveryDuration(time.Hour).Name("reports").Do(func(context.Context) error { return nil })
	require.NoError(t, job.Error())
	run := s.state.registeredRun(job.Job().ID())
	require.NoError(t, s.restart(job.Job(), run, 100*time.Millisecond))
	require.ErrorIs(t, receive(t, rejections), locked)
	event := receive(t, events)
	require.Equal(t, job.Job().ID(), event.JobID)
	require.Equal(t, JobSkipped, event.Type)
	require.Equal(t, string(JobSkipAdmission), event.Reason)
	require.ErrorIs(t, event.Error, context.DeadlineExceeded)
	require.Len(t, s.GocronScheduler().Jobs(), 1)
}

// TestShutdownWhileAcquiringLock prevents a late successful acquisition from starting a task.
func TestShutdownWhileAcquiringLock(t *testing.T) {
	s := New()
	entered := make(chan struct{}, 1)
	released := make(chan error, 1)
	events := make(chan JobEvent, 2)
	s.Observe(JobObserverFunc(func(_ context.Context, event JobEvent) { events <- event }))
	locker := LockerFunc(func(ctx context.Context, _ string) (gocron.Lock, error) {
		entered <- struct{}{}
		<-ctx.Done()
		return LockFunc(func(ctx context.Context) error {
			released <- ctx.Err()
			return nil
		}), nil
	})
	job := s.EveryDuration(time.Hour).Name("reports").WithoutOverlappingWithLocker(locker).
		Do(func(context.Context) error { return nil })
	require.NoError(t, job.Error())
	require.NoError(t, job.Job().RunNow())
	receive(t, entered)
	require.NoError(t, s.Stop())
	event := receive(t, events)
	require.Equal(t, JobSkipped, event.Type)
	require.Equal(t, string(JobSkipCanceled), event.Reason)
	require.ErrorIs(t, event.Error, context.Canceled)
	require.NoError(t, receive(t, released))
}

// TestNativeUpdateReplacesFluentExecution verifies admin uses the current native task.
func TestNativeUpdateReplacesFluentExecution(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	ran := make(chan string, 2)
	job := s.EveryMinute().Name("original").Do(func(context.Context) error {
		ran <- "original"
		return nil
	})
	require.NoError(t, job.Error())
	id := job.Job().ID()
	native := s.GocronScheduler()
	_, err := native.Update(id, gocron.DurationJob(time.Hour), nil)
	require.Error(t, err)
	require.NotNil(t, s.state.registeredRun(id))
	// Even a replacement with the same name and tags is a different task.
	replacement, err := native.Update(id, gocron.DurationJob(time.Minute), gocron.NewTask(func() {
		ran <- "replacement"
	}), gocron.WithName(job.Job().Name()), gocron.WithTags(job.Job().Tags()...))
	require.NoError(t, err)
	require.Equal(t, id, replacement.ID())
	require.Nil(t, s.state.registeredRun(id))
	require.Empty(t, s.JobMetadata())
	require.NoError(t, s.Admin().RestartSchedule(id.String()))
	require.Equal(t, "replacement", receive(t, ran))
}

// TestNativeRemovalPrunesExecutionPolicy verifies bulk removal also releases fluent state.
func TestNativeRemovalPrunesExecutionPolicy(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	drop := s.EveryMinute().Name("drop").Do(func(context.Context) error { return nil })
	keep := s.EveryMinute().Name("keep").Do(func(context.Context) error { return nil })
	require.NoError(t, drop.Error())
	require.NoError(t, keep.Error())
	native := s.GocronScheduler()
	native.RemoveByTags("name=drop")
	require.Nil(t, s.state.registeredRun(drop.Job().ID()))
	require.NotNil(t, s.state.registeredRun(keep.Job().ID()))
	require.ErrorIs(t, native.RemoveJob(drop.Job().ID()), gocron.ErrJobNotFound)
}

// TestSkippedTasksDoNotDecorateContext verifies the decorator only runs when a task is admitted.
func TestSkippedTasksDoNotDecorateContext(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	var calls atomic.Int32
	s.WithTaskContextDecorator(func(ctx context.Context) context.Context {
		calls.Add(1)
		return ctx
	})
	events := make(chan JobEvent, 2)
	s.Observe(JobObserverFunc(func(_ context.Context, event JobEvent) { events <- event }))
	job := s.EveryMinute().Do(func(context.Context) error { return nil })
	require.NoError(t, job.Error())
	require.NoError(t, s.PauseAll())
	require.NoError(t, job.Job().RunNow())
	require.Equal(t, string(JobSkipPaused), receive(t, events).Reason)
	require.Zero(t, calls.Load())
}

// afterRegistrationAdapter allows interop changes before the fluent registration returns.
type afterRegistrationAdapter struct {
	SchedulerAdapter
	after func(gocron.Job)
}

// NewJob publishes a native job and invokes the test checkpoint before returning it.
func (s afterRegistrationAdapter) NewJob(definition gocron.JobDefinition, task gocron.Task, options ...gocron.JobOption) (gocron.Job, error) {
	job, err := s.SchedulerAdapter.NewJob(definition, task, options...)
	if err == nil {
		s.after(job)
	}
	return job, err
}

// TestRemovalDuringRegistrationDoesNotPublishStaleState exercises an immediate native callback.
func TestRemovalDuringRegistrationDoesNotPublishStaleState(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	native := s.GocronScheduler()
	builder := s.EveryMinute()
	builder.scheduler = afterRegistrationAdapter{SchedulerAdapter: s.s, after: func(job gocron.Job) {
		require.NoError(t, native.RemoveJob(job.ID()))
	}}
	builder.Do(func(context.Context) error { return nil })
	require.NoError(t, builder.Error())
	require.Nil(t, s.state.registeredRun(builder.Job().ID()))
	require.Empty(t, s.state.metadataCopy())
}

// TestShutdownDuringContextDecoration suppresses a task if shutdown arrives during decoration.
func TestShutdownDuringContextDecoration(t *testing.T) {
	s := New()
	decorating := make(chan struct{}, 1)
	events := make(chan JobEvent, 2)
	s.Observe(JobObserverFunc(func(_ context.Context, event JobEvent) { events <- event }))
	s.WithTaskContextDecorator(func(ctx context.Context) context.Context {
		decorating <- struct{}{}
		<-ctx.Done()
		return context.Background()
	})
	job := s.EveryMinute().Do(func(context.Context) error { return nil })
	require.NoError(t, job.Error())
	require.NoError(t, job.Job().RunNow())
	receive(t, decorating)
	require.NoError(t, s.GocronScheduler().ShutdownWithContext(context.Background()))
	event := receive(t, events)
	require.Equal(t, JobSkipped, event.Type)
	require.Equal(t, string(JobSkipCanceled), event.Reason)
	require.ErrorIs(t, event.Error, context.Canceled)
}

// TestShutdownCancelsAdmissionDeadline releases a pending request at shutdown.
func TestShutdownCancelsAdmissionDeadline(t *testing.T) {
	lockAttempted := make(chan struct{}, 1)
	s := New(gocron.WithDistributedLocker(LockerFunc(func(context.Context, string) (gocron.Lock, error) {
		lockAttempted <- struct{}{}
		return nil, errors.New("scheduler lock is held")
	})))
	events := make(chan JobEvent, 2)
	s.Observe(JobObserverFunc(func(_ context.Context, event JobEvent) { events <- event }))
	job := s.EveryMinute().Do(func(context.Context) error { return nil })
	require.NoError(t, job.Error())
	require.NoError(t, s.restart(job.Job(), s.state.registeredRun(job.Job().ID()), 100*time.Millisecond))
	receive(t, lockAttempted)
	require.NoError(t, s.GocronScheduler().Shutdown())
	require.ErrorIs(t, s.state.lifecycle.Err(), context.Canceled)
	select {
	case event := <-events:
		t.Fatalf("unexpected event from a closed scheduler: %#v", event)
	case <-time.After(150 * time.Millisecond):
	}
}

// TestRestartWithElapsedGlobalStartDate checks the native registration error and migration.
func TestRestartWithElapsedGlobalStartDate(t *testing.T) {
	for _, allowElapsed := range []bool{false, true} {
		t.Run(fmt.Sprintf("allow elapsed date=%t", allowElapsed), func(t *testing.T) {
			clock := clockwork.NewFakeClock()
			date := clock.Now().Add(time.Minute)
			start := gocron.WithStartDateTime(date)
			if allowElapsed {
				start = gocron.WithStartDateTimePast(date)
			}
			s := New(gocron.WithClock(clock), gocron.WithGlobalJobOptions(gocron.WithStartAt(start)))
			t.Cleanup(func() { require.NoError(t, s.Stop()) })
			ran := make(chan struct{}, 1)
			job := s.EveryDuration(time.Hour).Do(func(context.Context) error {
				ran <- struct{}{}
				return nil
			})
			require.NoError(t, job.Error())
			require.NoError(t, s.PauseAll())
			clock.Advance(2 * time.Minute)
			err := s.Admin().RestartSchedule(job.Job().ID().String())
			if allowElapsed {
				require.NoError(t, err)
				receive(t, ran)
			} else {
				require.ErrorIs(t, err, gocron.ErrWithStartDateTimePast)
				require.ErrorContains(t, err, "gocron.WithStartDateTimePast")
				require.Len(t, s.GocronScheduler().Jobs(), 1)
			}
		})
	}
}

// TestTaskErrorsReachNativeListeners verifies regular and manual failures keep their native outcome.
func TestTaskErrorsReachNativeListeners(t *testing.T) {
	nativeErrors := make(chan error, 2)
	s := New(gocron.WithGlobalJobOptions(gocron.WithEventListeners(gocron.AfterJobRunsWithError(
		func(_ uuid.UUID, _ string, err error) { nativeErrors <- err },
	))))
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	events := make(chan JobEvent, 4)
	s.Observe(JobObserverFunc(func(_ context.Context, event JobEvent) { events <- event }))
	taskErr := errors.New("task failed")
	job := s.EveryMinute().Do(func(context.Context) error { return taskErr })
	require.NoError(t, job.Error())
	require.NoError(t, job.Job().RunNow())
	require.ErrorIs(t, receive(t, nativeErrors), taskErr)

	require.NoError(t, s.Admin().RestartSchedule(job.Job().ID().String()))
	require.ErrorIs(t, receive(t, nativeErrors), taskErr)
	for attempt := 1; attempt <= 2; attempt++ {
		require.Equal(t, JobStarted, receive(t, events).Type)
		failed := receive(t, events)
		require.Equal(t, JobFailed, failed.Type)
		require.Equal(t, attempt, failed.Attempt)
		require.ErrorIs(t, failed.Error, taskErr)
	}
}

// TestRestartSkipsWhileRecurringTaskRuns proves the two native job IDs share the same overlap guard.
func TestRestartSkipsWhileRecurringTaskRuns(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	started := make(chan struct{}, 1)
	events := make(chan JobEvent, 4)
	s.Observe(JobObserverFunc(func(_ context.Context, event JobEvent) { events <- event }))
	job := s.EveryMinute().WithoutOverlapping().Do(func(ctx context.Context) error {
		started <- struct{}{}
		<-ctx.Done()
		return nil
	})
	require.NoError(t, job.Error())
	require.NoError(t, job.Job().RunNow())
	receive(t, started)
	require.Equal(t, JobStarted, receive(t, events).Type)

	require.NoError(t, s.Admin().RestartSchedule(job.Job().ID().String()))
	event := receive(t, events)
	require.Equal(t, job.Job().ID(), event.JobID)
	require.Equal(t, JobSkipped, event.Type)
	require.Equal(t, string(JobSkipOverlap), event.Reason)
	require.Eventually(t, func() bool { return len(s.GocronScheduler().Jobs()) == 1 }, time.Second, time.Millisecond)
}

// TestExpiredManualRequestCannotRunAfterLockAcquisition verifies late admission cannot run the task.
func TestExpiredManualRequestCannotRunAfterLockAcquisition(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	events := make(chan JobEvent, 2)
	released := make(chan struct{}, 1)
	s.Observe(JobObserverFunc(func(_ context.Context, event JobEvent) { events <- event }))
	locker := LockerFunc(func(ctx context.Context, _ string) (gocron.Lock, error) {
		<-ctx.Done()
		return LockFunc(func(_ context.Context) error {
			released <- struct{}{}
			return nil
		}), nil
	})
	job := s.EveryMinute().WithoutOverlappingWithLocker(locker).Do(func(context.Context) error { return nil })
	require.NoError(t, job.Error())
	run := s.state.registeredRun(job.Job().ID())
	require.NoError(t, s.restart(job.Job(), run, 100*time.Millisecond))
	receive(t, released)
	event := receive(t, events)
	require.Equal(t, JobSkipped, event.Type)
	require.Equal(t, string(JobSkipAdmission), event.Reason)
	require.Zero(t, run.attempts.Load())
}

// TestNativeRegistrationFailureDiscardsRun verifies a rejected job retains no execution state.
func TestNativeRegistrationFailureDiscardsRun(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	job := s.Cron("not a cron").Do(func(context.Context) error { return nil })
	require.ErrorIs(t, job.Error(), gocron.ErrCronJobParse)
	require.Nil(t, job.Job())
	require.Empty(t, s.state.runs)
	require.Empty(t, s.JobMetadata())
}

// TestQueuedManualRunIsCanceledWhenJobIsRemoved verifies pending work does not outlive its schedule.
func TestQueuedManualRunIsCanceledWhenJobIsRemoved(t *testing.T) {
	s := New(gocron.WithLimitConcurrentJobs(1, gocron.LimitModeWait))
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	blocked := make(chan struct{}, 1)
	release := make(chan struct{})
	blocker := s.EveryMinute().Do(func(ctx context.Context) error {
		blocked <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil
	})
	require.NoError(t, blocker.Error())
	require.NoError(t, blocker.Job().RunNow())
	receive(t, blocked)

	job := s.EveryMinute().Name("reports").Do(func(context.Context) error { return nil })
	require.NoError(t, job.Error())
	id := job.Job().ID()
	events := make(chan JobEvent, 2)
	s.Observe(JobObserverFunc(func(_ context.Context, event JobEvent) {
		if event.JobID == id {
			events <- event
		}
	}))
	require.NoError(t, s.Admin().RestartSchedule(id.String()))
	require.Eventually(t, func() bool { return s.GocronScheduler().JobsWaitingInQueue() == 1 }, time.Second, time.Millisecond)
	require.Len(t, s.getJobsList(), 2)
	require.NoError(t, s.GocronScheduler().RemoveJob(id))
	close(release)
	event := receive(t, events)
	require.Equal(t, JobSkipped, event.Type)
	require.Equal(t, string(JobSkipCanceled), event.Reason)
}

// TestCommandNamesSelectLockKeys verifies that explicit names and executable arguments stay independent.
func TestCommandNamesSelectLockKeys(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	keys := make(chan string, 2)
	runner := CommandRunnerFunc(func(context.Context, string, []string) error { return nil })
	locker := LockerFunc(func(_ context.Context, key string) (gocron.Lock, error) {
		keys <- key
		return LockFunc(func(context.Context) error { return nil }), nil
	})
	command := s.EveryMinute().WithCommandRunner(runner).WithoutOverlappingWithLocker(locker).
		Name("nightly-report").Command("report:generate", "--format=csv")
	executable := s.EveryMinute().WithCommandRunner(runner).WithoutOverlappingWithLocker(locker).
		Name("backup-report").Exec("/bin/report", "--archive")
	for _, tc := range []struct {
		job          *JobBuilder
		name, target string
	}{
		{command, "nightly-report", "report:generate --format=csv"},
		{executable, "backup-report", "/bin/report --archive"},
	} {
		require.NoError(t, tc.job.Error())
		require.Equal(t, tc.name, tc.job.Job().Name())
		require.Equal(t, tc.target, s.JobMetadata()[tc.job.Job().ID()].Command)
		require.NoError(t, tc.job.Job().RunNow())
		require.Equal(t, tc.name, receive(t, keys))
	}
}

// rejectingRegistration embeds native job discovery and rejects only a new registration.
type rejectingRegistration struct {
	gocron.Scheduler
	err error
}

// NewJob reports a failure before the temporary job can enter the queue.
func (s rejectingRegistration) NewJob(gocron.JobDefinition, gocron.Task, ...gocron.JobOption) (gocron.Job, error) {
	return nil, s.err
}

// TestRestartPropagatesNativeRegistrationError exercises an ordinary native registration failure.
func TestRestartPropagatesNativeRegistrationError(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	job := s.EveryMinute().Do(func(context.Context) error { return nil })
	require.NoError(t, job.Error())
	native := s.s
	defer func() { s.s = native }()
	expected := errors.New("registration failed")
	s.s = rejectingRegistration{Scheduler: native, err: expected}
	require.ErrorIs(t, s.Admin().RestartSchedule(job.Job().ID().String()), expected)
	require.Len(t, native.Jobs(), 1)
}

// TestCancellationDuringBeforeHookPreventsTask verifies a started attempt reports cancellation.
func TestCancellationDuringBeforeHookPreventsTask(t *testing.T) {
	s := New()
	hookEntered := make(chan struct{}, 1)
	ran := make(chan struct{}, 1)
	failed := make(chan error, 1)
	job := s.EveryMinute().Before(func(ctx context.Context) {
		hookEntered <- struct{}{}
		<-ctx.Done()
	}).OnFailure(func(_ context.Context, err error) {
		failed <- err
	}).Do(func(context.Context) error {
		ran <- struct{}{}
		return nil
	})
	require.NoError(t, job.Error())
	require.NoError(t, job.Job().RunNow())
	receive(t, hookEntered)
	require.NoError(t, s.Stop())
	require.ErrorIs(t, receive(t, failed), context.Canceled)
	require.Empty(t, ran)
}

// TestJobLockerRejectionIsObservable verifies both Scheduler and native lock events.
func TestJobLockerRejectionIsObservable(t *testing.T) {
	native := make(chan error, 1)
	s := New(gocron.WithGlobalJobOptions(gocron.WithEventListeners(gocron.AfterLockError(
		func(_ uuid.UUID, _ string, err error) { native <- err },
	))))
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	events := make(chan JobEvent, 2)
	s.Observe(JobObserverFunc(func(_ context.Context, event JobEvent) { events <- event }))
	rejection := errors.New("lease already held")
	locker := LockerFunc(func(context.Context, string) (gocron.Lock, error) { return nil, rejection })
	job := s.EveryMinute().Name("reports").WithoutOverlappingWithLocker(locker).
		Do(func(context.Context) error { return nil })
	require.NoError(t, job.Error())
	require.NoError(t, job.Job().RunNow())
	event := receive(t, events)
	require.Equal(t, job.Job().ID(), event.JobID)
	require.Equal(t, JobSkipped, event.Type)
	require.Equal(t, string(JobSkipLock), event.Reason)
	require.ErrorIs(t, event.Error, rejection)
	require.ErrorIs(t, receive(t, native), rejection)
}

// TestNilDistributedLockerFailsRegistration prevents accidental in-process-only locking.
func TestNilDistributedLockerFailsRegistration(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	job := s.EveryMinute().WithoutOverlappingWithLocker(nil).Do(func(context.Context) error { return nil })
	require.ErrorIs(t, job.Error(), gocron.ErrWithDistributedJobLockerNil)
	require.Nil(t, job.Job())
	require.Empty(t, s.Jobs())
}

// TestDetachedDecoratorRetainsShutdown verifies cancellation reaches a task already running.
func TestDetachedDecoratorRetainsShutdown(t *testing.T) {
	type key struct{}
	s := New().WithTaskContextDecorator(func(context.Context) context.Context {
		return context.WithValue(context.Background(), key{}, "reports")
	})
	entered := make(chan any, 1)
	stopped := make(chan error, 1)
	job := s.EveryMinute().Do(func(ctx context.Context) error {
		entered <- ctx.Value(key{})
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
		stopped <- ctx.Err()
		return nil
	})
	require.NoError(t, job.Error())
	require.NoError(t, job.Job().RunNow())
	require.Equal(t, "reports", receive(t, entered))
	require.NoError(t, s.Stop())
	require.ErrorIs(t, receive(t, stopped), context.Canceled)
}

// TestTaskContextPreservesEarlierDeadline verifies a decorator cannot extend the native deadline.
func TestTaskContextPreservesEarlierDeadline(t *testing.T) {
	now := time.Now()
	native, cancelNative := context.WithDeadline(context.Background(), now.Add(time.Minute))
	t.Cleanup(cancelNative)
	decorated, cancelDecorated := context.WithDeadline(context.Background(), now.Add(time.Hour))
	t.Cleanup(cancelDecorated)
	ctx, release := withTaskContext(native, decorated)
	t.Cleanup(release)
	deadline, ok := ctx.Deadline()
	require.True(t, ok)
	require.Equal(t, now.Add(time.Minute), deadline)
	cancelNative()
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("native cancellation did not reach the decorated context")
	}
	require.ErrorIs(t, ctx.Err(), context.Canceled)
}

// TestRegistrationAfterShutdownReturnsCancellation verifies no phantom job is published.
func TestRegistrationAfterShutdownReturnsCancellation(t *testing.T) {
	s := New()
	require.NoError(t, s.Stop())
	job := s.EveryMinute().Do(func(context.Context) error { return nil })
	require.ErrorIs(t, job.Error(), context.Canceled)
	require.Nil(t, job.Job())
	require.Empty(t, s.state.runs)
}

// TestShutdownDuringRegistrationDiscardsNativeAcknowledgment exercises a shutdown between native registration and return.
func TestShutdownDuringRegistrationDiscardsNativeAcknowledgment(t *testing.T) {
	s := New()
	builder := s.EveryMinute()
	builder.scheduler = afterRegistrationAdapter{
		SchedulerAdapter: s.s,
		after: func(gocron.Job) {
			require.NoError(t, s.Stop())
		},
	}
	job := builder.Do(func(context.Context) error { return nil })
	require.ErrorIs(t, job.Error(), context.Canceled)
	require.Nil(t, job.Job())
	require.Empty(t, s.state.runs)
	require.Empty(t, s.JobMetadata())
}

// TestRegistrationRejectsMissingNativeJob gives an invalid adapter result a useful error.
func TestRegistrationRejectsMissingNativeJob(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	builder := s.EveryMinute()
	builder.scheduler = rejectingRegistration{Scheduler: s.s}
	job := builder.Do(func(context.Context) error { return nil })
	require.ErrorContains(t, job.Error(), "native registration returned no job")
	require.Nil(t, job.Job())
	require.Empty(t, s.state.runs)
}

// TestSchedulerCommandRunnerDefaultPreservesFrameworkSetup exercises the generated application's configuration style.
func TestSchedulerCommandRunnerDefaultPreservesFrameworkSetup(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	calls := make(chan string, 3)
	runner := func(label string) CommandRunnerFunc {
		return func(context.Context, string, []string) error {
			calls <- label
			return nil
		}
	}
	s.WithCommandRunner(runner("original app runner"))
	before := s.DailyAt("08:00").Command("reports:generate")
	s.WithCommandRunner(runner("updated app runner"))
	s.WithCommandRunner(nil)
	override := s.EveryMinute().WithCommandRunner(runner("job override")).Exec("report-test")
	after := s.Cron("30 9 * * *").Command("reports:archive")
	for _, tc := range []struct {
		job  *JobBuilder
		want string
	}{{before, "original app runner"}, {override, "job override"}, {after, "updated app runner"}} {
		require.NoError(t, tc.job.Error())
		require.NoError(t, tc.job.Job().RunNow())
		require.Equal(t, tc.want, receive(t, calls))
	}
}

// TestSchedulerCalendarClockDefaultKeepsJobOverridesLocal verifies both new-builder paths share the clock default.
func TestSchedulerCalendarClockDefaultKeepsJobOverridesLocal(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	events := make(chan JobEvent, 4)
	s.Observe(JobObserverFunc(func(_ context.Context, event JobEvent) { events <- event }))
	sunday := func() time.Time { return time.Date(2026, time.November, 29, 12, 0, 0, 0, time.UTC) }
	monday := func() time.Time { return sunday().Add(24 * time.Hour) }
	s.WithNowFunc(sunday)
	s.WithNowFunc(nil)
	task := func(context.Context) error { return nil }
	override := s.Daily().Timezone("UTC").WithNowFunc(monday).Weekdays().Do(task)
	regular := s.EveryDuration(time.Hour).Timezone("UTC").Weekdays().Do(task)
	require.NoError(t, override.Error())
	require.NoError(t, regular.Error())
	require.NoError(t, override.Job().RunNow())
	require.Equal(t, JobStarted, receive(t, events).Type)
	require.Equal(t, JobSucceeded, receive(t, events).Type)
	require.NoError(t, regular.Job().RunNow())
	require.Equal(t, string(JobSkipCalendar), receive(t, events).Reason)
}

// TestUnnamedJobLocksUseHandlerIdentity verifies unrelated handlers and their manual runs use stable keys.
func TestUnnamedJobLocksUseHandlerIdentity(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	keys := make(chan string, 3)
	locker := LockerFunc(func(_ context.Context, key string) (gocron.Lock, error) {
		keys <- key
		return LockFunc(func(context.Context) error { return nil }), nil
	})
	first := s.EveryMinute().WithoutOverlappingWithLocker(locker).Do(sampleHandler)
	second := s.EveryMinute().WithoutOverlappingWithLocker(locker).Do(func(context.Context) error { return nil })
	for _, job := range []*JobBuilder{first, second} {
		require.NoError(t, job.Error())
		require.NoError(t, job.Job().RunNow())
	}
	key, otherKey := receive(t, keys), receive(t, keys)
	require.NotEqual(t, key, otherKey)
	require.Contains(t, []string{key, otherKey}, "goforj.dev/scheduler/v2.sampleHandler")

	require.NoError(t, s.Admin().RestartSchedule(first.Job().ID().String()))
	require.Equal(t, "goforj.dev/scheduler/v2.sampleHandler", receive(t, keys))
}

// TestUnnamedJobPreservesConfiguredNativeLockName verifies gocron names take precedence.
func TestUnnamedJobPreservesConfiguredNativeLockName(t *testing.T) {
	s := New(gocron.WithGlobalJobOptions(gocron.WithName("native-reports")))
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	keys := make(chan string, 2)
	locker := LockerFunc(func(_ context.Context, key string) (gocron.Lock, error) {
		keys <- key
		return LockFunc(func(context.Context) error { return nil }), nil
	})
	job := s.EveryMinute().WithoutOverlappingWithLocker(locker).Do(sampleHandler)
	require.NoError(t, job.Error())
	require.NoError(t, job.Job().RunNow())
	require.Equal(t, "native-reports", receive(t, keys))
	require.NoError(t, s.Admin().RestartSchedule(job.Job().ID().String()))
	require.Equal(t, "native-reports", receive(t, keys))
}

// TestNativeRegistrationSharesShutdownContract verifies native additions and updates reject a stopped scheduler.
func TestNativeRegistrationSharesShutdownContract(t *testing.T) {
	s := New()
	native := s.GocronScheduler()
	duration := gocron.DurationJob(time.Hour)
	task := gocron.NewTask(func() {})
	job, err := native.NewJob(duration, task)
	require.NoError(t, err)
	require.Len(t, s.Jobs(), 1)
	id := job.ID()
	require.NoError(t, native.Shutdown())

	newJob, err := native.NewJob(duration, task)
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, newJob)

	updated, err := native.Update(id, duration, task)
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, updated)
}

// TestCancellationDuringStartObservationSkipsBeforeHook verifies a started event cannot leave a canceled job running.
func TestCancellationDuringStartObservationSkipsBeforeHook(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s.WithTaskContextDecorator(func(context.Context) context.Context { return ctx })
	events := make(chan JobEvent, 2)
	s.Observe(JobObserverFunc(func(_ context.Context, event JobEvent) {
		if event.Type == JobStarted {
			cancel()
		}
		events <- event
	}))
	called := make(chan struct{}, 1)
	job := s.EveryMinute().Before(func(context.Context) {
		called <- struct{}{}
	}).Do(func(context.Context) error {
		called <- struct{}{}
		return nil
	})
	require.NoError(t, job.Error())
	require.NoError(t, job.Job().RunNow())
	require.Equal(t, JobStarted, receive(t, events).Type)
	event := receive(t, events)
	require.Equal(t, JobFailed, event.Type)
	require.ErrorIs(t, event.Error, context.Canceled)
	require.Empty(t, called)
}

// TestReusedBuilderRunnerReset checks that only retained jobs share a runner override.
func TestReusedBuilderRunnerReset(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	calls := make(chan string, 3)
	runner := func(label string) CommandRunnerFunc {
		return func(context.Context, string, []string) error { calls <- label; return nil }
	}
	s.WithCommandRunner(runner("default"))
	builder := s.EveryMinute().WithCommandRunner(runner("override")).RetainState()
	for _, want := range []string{"override", "override", "default"} {
		builder.EveryMinute().Exec("report")
		require.NoError(t, builder.Error())
		require.NoError(t, builder.Job().RunNow())
		require.Equal(t, want, receive(t, calls))
	}
}

// TestReusedBuilderClockReset checks weekday filtering after a job-specific clock.
func TestReusedBuilderClockReset(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	events := make(chan JobEvent, 4)
	s.Observe(JobObserverFunc(func(_ context.Context, event JobEvent) { events <- event }))
	sunday := time.Date(2026, time.November, 29, 12, 0, 0, 0, time.UTC)
	s.WithNowFunc(func() time.Time { return sunday })
	task := func(context.Context) error { return nil }
	builder := s.Daily().WithNowFunc(func() time.Time { return sunday.Add(24 * time.Hour) })
	builder.Timezone("UTC").Weekdays().Do(task)
	require.NoError(t, builder.Error())
	first := builder.Job()
	builder.Daily().Timezone("UTC").Weekdays().Do(task)
	require.NoError(t, builder.Error())
	require.NoError(t, first.RunNow())
	require.Equal(t, JobStarted, receive(t, events).Type)
	require.Equal(t, JobSucceeded, receive(t, events).Type)
	require.NoError(t, builder.Job().RunNow())
	require.Equal(t, string(JobSkipCalendar), receive(t, events).Reason)
}
