package scheduler

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/google/uuid"
	"github.com/jonboulle/clockwork"
	"github.com/stretchr/testify/require"
)

func TestSchedulerEveryDo(t *testing.T) {
	clock := clockwork.NewFakeClock()

	s, err := NewWithError(gocron.WithClock(clock))
	require.NoError(t, err)
	defer func() { _ = s.Stop() }()

	var called atomic.Bool
	s.Every(1).Seconds().Do(func(context.Context) error { called.Store(true); return nil })

	clock.Advance(time.Second)
	require.Eventually(t, called.Load, 150*time.Millisecond, 10*time.Millisecond)
}

func TestSchedulerCronDo(t *testing.T) {
	s, err := NewWithError()
	require.NoError(t, err)
	require.NoError(t, s.Stop())
}

func TestSchedulerWithTaskContextDecorator(t *testing.T) {
	clock := clockwork.NewFakeClock()

	s, err := NewWithError(gocron.WithClock(clock))
	require.NoError(t, err)
	defer func() { _ = s.Stop() }()

	type ctxKey string
	const key ctxKey = "runtime"

	s.WithTaskContextDecorator(func(ctx context.Context) context.Context {
		return context.WithValue(ctx, key, "scheduler")
	})

	got := make(chan string, 1)
	s.EverySecond().Do(func(ctx context.Context) error {
		if value, _ := ctx.Value(key).(string); value != "" {
			got <- value
		}
		return nil
	})

	clock.Advance(time.Second)
	require.Eventually(t, func() bool {
		select {
		case value := <-got:
			return value == "scheduler"
		default:
			return false
		}
	}, 150*time.Millisecond, 10*time.Millisecond)
}

func TestPauseResumeAllUniversal(t *testing.T) {
	clock := clockwork.NewFakeClock()
	s, err := NewWithError(gocron.WithClock(clock))
	require.NoError(t, err)
	defer func() { _ = s.Stop() }()

	var doCount atomic.Int32
	var runnerCount atomic.Int32

	var mu sync.Mutex
	var skipped []JobEvent
	s.Observe(JobObserverFunc(func(_ context.Context, event JobEvent) {
		if event.Type == JobSkipped {
			mu.Lock()
			skipped = append(skipped, event)
			mu.Unlock()
		}
	}))

	runner := CommandRunnerFunc(func(_ context.Context, _ string, _ []string) error {
		runnerCount.Add(1)
		return nil
	})

	s.WithCommandRunner(runner).EverySecond().Do(func(context.Context) error { doCount.Add(1); return nil })
	s.WithCommandRunner(runner).EverySecond().Command("noop")
	s.WithCommandRunner(runner).EverySecond().Exec("/usr/bin/env", "echo", "ok")

	require.NoError(t, s.PauseAll())
	require.True(t, s.IsPausedAll())

	clock.Advance(2 * time.Second)
	time.Sleep(20 * time.Millisecond)

	require.Equal(t, int32(0), doCount.Load())
	require.Equal(t, int32(0), runnerCount.Load())
	require.Len(t, s.Jobs(), 3)

	mu.Lock()
	require.NotEmpty(t, skipped)
	for _, event := range skipped {
		require.Equal(t, string(JobSkipPaused), event.Reason)
	}
	mu.Unlock()

	require.NoError(t, s.ResumeAll())
	require.False(t, s.IsPausedAll())

	clock.Advance(time.Second)
	require.Eventually(t, func() bool {
		return doCount.Load() > 0 && runnerCount.Load() > 0
	}, 250*time.Millisecond, 10*time.Millisecond)
}

func TestPauseResumeSingleJobByTargetKind(t *testing.T) {
	tests := []struct {
		name     string
		schedule func(s *Scheduler, hits *atomic.Int32)
	}{
		{
			name: "function",
			schedule: func(s *Scheduler, hits *atomic.Int32) {
				s.EverySecond().Name("fn").Do(func(context.Context) error { hits.Add(1); return nil })
			},
		},
		{
			name: "command",
			schedule: func(s *Scheduler, hits *atomic.Int32) {
				runner := CommandRunnerFunc(func(_ context.Context, _ string, _ []string) error {
					hits.Add(1)
					return nil
				})
				s.WithCommandRunner(runner).EverySecond().Name("cmd").Command("noop")
			},
		},
		{
			name: "exec",
			schedule: func(s *Scheduler, hits *atomic.Int32) {
				runner := CommandRunnerFunc(func(_ context.Context, _ string, _ []string) error {
					hits.Add(1)
					return nil
				})
				s.WithCommandRunner(runner).EverySecond().Name("exe").Exec("/usr/bin/env", "echo", "ok")
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clock := clockwork.NewFakeClock()
			s, err := NewWithError(gocron.WithClock(clock))
			require.NoError(t, err)
			defer func() { _ = s.Stop() }()

			var hits atomic.Int32
			tc.schedule(s, &hits)

			meta := s.JobMetadata()
			require.Len(t, meta, 1)
			var id uuid.UUID
			for jobID := range meta {
				id = jobID
			}

			require.NoError(t, s.PauseJob(id))
			require.True(t, s.IsJobPaused(id))
			clock.Advance(2 * time.Second)
			time.Sleep(20 * time.Millisecond)
			require.Equal(t, int32(0), hits.Load())
			require.Len(t, s.Jobs(), 1)

			require.NoError(t, s.ResumeJob(id))
			require.False(t, s.IsJobPaused(id))
			clock.Advance(time.Second)
			require.Eventually(t, func() bool { return hits.Load() > 0 }, 250*time.Millisecond, 10*time.Millisecond)
		})
	}
}

func TestRunNowWhenPausedIsSkippedUntilResumed(t *testing.T) {
	s, err := NewWithError()
	require.NoError(t, err)
	defer func() { _ = s.Stop() }()

	events := make(chan JobEvent, 3)
	s.Observe(JobObserverFunc(func(_ context.Context, event JobEvent) { events <- event }))
	b := s.EveryMinute().Do(func(context.Context) error { return nil })
	require.NotNil(t, b.Job())
	id := b.Job().ID()

	require.NoError(t, s.PauseJob(id))
	require.NoError(t, b.Job().RunNow())
	skipped := receive(t, events)
	require.Equal(t, JobSkipped, skipped.Type)
	require.Equal(t, string(JobSkipPaused), skipped.Reason)

	require.NoError(t, s.ResumeJob(id))
	require.False(t, s.IsJobPaused(id))
	require.NoError(t, b.Job().RunNow())
	require.Equal(t, JobStarted, receive(t, events).Type)
	require.Equal(t, JobSucceeded, receive(t, events).Type)
}

func TestRunNowWhenGloballyPausedIsSkippedUntilResumed(t *testing.T) {
	s, err := NewWithError()
	require.NoError(t, err)
	defer func() { _ = s.Stop() }()

	events := make(chan JobEvent, 3)
	s.Observe(JobObserverFunc(func(_ context.Context, event JobEvent) { events <- event }))
	b := s.EveryMinute().Do(func(context.Context) error { return nil })
	require.NotNil(t, b.Job())

	require.NoError(t, s.PauseAll())
	require.NoError(t, b.Job().RunNow())
	skipped := receive(t, events)
	require.Equal(t, JobSkipped, skipped.Type)
	require.Equal(t, string(JobSkipPaused), skipped.Reason)

	require.NoError(t, s.ResumeAll())
	require.False(t, s.IsPausedAll())
	require.NoError(t, b.Job().RunNow())
	require.Equal(t, JobStarted, receive(t, events).Type)
	require.Equal(t, JobSucceeded, receive(t, events).Type)
}

func TestJobsInfoIncludesPausedAndIsStable(t *testing.T) {
	clock := clockwork.NewFakeClock()
	s, err := NewWithError(gocron.WithClock(clock))
	require.NoError(t, err)
	defer func() { _ = s.Stop() }()

	s.EverySecond().Name("b").Do(func(context.Context) error { return nil })
	s.EverySecond().Name("a").Do(func(context.Context) error { return nil })

	jobs := s.JobsInfo()
	require.Len(t, jobs, 2)
	require.Equal(t, "a", jobs[0].Name)
	require.Equal(t, "b", jobs[1].Name)
	for _, job := range jobs {
		require.NotEqual(t, uuid.Nil, job.ID)
		require.NotEmpty(t, job.TargetKind)
		require.False(t, job.Paused)
	}

	meta := s.JobMetadata()
	var pausedID uuid.UUID
	for id, m := range meta {
		if m.Name == "a" {
			pausedID = id
			break
		}
	}
	require.NotEqual(t, uuid.Nil, pausedID)
	require.NoError(t, s.PauseJob(pausedID))

	jobs = s.JobsInfo()
	require.Len(t, jobs, 2)
	require.Equal(t, "a", jobs[0].Name)
	require.True(t, jobs[0].Paused)
	require.False(t, jobs[1].Paused)
}
