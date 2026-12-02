package scheduler

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/google/uuid"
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
