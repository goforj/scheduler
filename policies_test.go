package scheduler

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/goforj/cache"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// TestOncePerOccurrenceCoordinatesReplicas verifies failures retain claims and a distinct ID remains eligible.
func TestOncePerOccurrenceCoordinatesReplicas(t *testing.T) {
	ctx := context.Background()
	store := cache.NewMemoryStore(ctx)
	left, right := New(), New()
	t.Cleanup(func() { require.NoError(t, left.Stop()); require.NoError(t, right.Stop()) })
	events := make(chan JobEvent, 12)
	observer := JobObserverFunc(func(_ context.Context, e JobEvent) { events <- e })
	left.Observe(observer)
	right.Observe(observer)
	var period atomic.Value
	period.Store("2026-12-01")
	failed := errors.New("report failed")
	register := func(s *Scheduler) *JobBuilder {
		return s.EveryMinute().Name("reports").OncePerOccurrence(store, time.Minute, func(context.Context) (string, error) {
			return period.Load().(string), nil
		}).Do(func(context.Context) error { return failed })
	}
	first, second := register(left), register(right)
	require.NoError(t, first.Error())
	require.NoError(t, second.Error())
	for _, job := range []*JobBuilder{first, second} {
		require.NoError(t, job.Job().RunNow())
	}
	var started, rejected int
	for range 3 {
		event := receive(t, events)
		switch event.Type {
		case JobStarted:
			started++
		case JobSkipped:
			rejected++
			require.Equal(t, string(JobSkipOccurrence), event.Reason)
		case JobFailed:
			require.ErrorIs(t, event.Error, failed)
		}
	}
	require.Equal(t, 1, started)
	require.Equal(t, 1, rejected)

	require.NoError(t, right.Admin().RestartSchedule(second.Job().ID().String()))
	require.Equal(t, JobStarted, receive(t, events).Type)
	require.Equal(t, JobFailed, receive(t, events).Type)

	period.Store("2026-12-02")
	require.NoError(t, first.Job().RunNow())
	require.Equal(t, JobStarted, receive(t, events).Type)
	require.Equal(t, JobFailed, receive(t, events).Type)
}

// nativePolicyScheduler exposes errors reported to native gocron listeners.
func nativePolicyScheduler() (*Scheduler, <-chan error) {
	events := make(chan error, 2)
	return New(gocron.WithGlobalJobOptions(gocron.WithEventListeners(gocron.AfterJobRunsWithError(
		func(_ uuid.UUID, _ string, err error) { events <- err },
	)))), events
}

// TestRunIfIsEvaluatedPerRun verifies short-circuiting, live values, and manual safety checks.
func TestRunIfIsEvaluatedPerRun(t *testing.T) {
	s, native := nativePolicyScheduler()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	events := make(chan JobEvent, 6)
	s.Observe(JobObserverFunc(func(_ context.Context, e JobEvent) { events <- e }))
	var ready atomic.Bool
	var backendDown atomic.Bool
	var secondCalls atomic.Int32
	expected := errors.New("readiness unavailable")
	job := s.EveryMinute().RunIf(func(context.Context) (bool, error) {
		return ready.Load(), nil
	}).RunIf(func(context.Context) (bool, error) {
		secondCalls.Add(1)
		if backendDown.Load() {
			return false, expected
		}
		return true, nil
	}).Do(func(context.Context) error { return nil })
	require.NoError(t, job.Error())
	require.Zero(t, secondCalls.Load())

	require.NoError(t, job.Job().RunNow())
	require.Equal(t, string(JobSkipCondition), receive(t, events).Reason)
	require.Zero(t, secondCalls.Load())

	ready.Store(true)
	backendDown.Store(true)
	require.NoError(t, s.Admin().RestartSchedule(job.Job().ID().String()))
	event := receive(t, events)
	require.Equal(t, string(JobSkipCondition), event.Reason)
	require.ErrorIs(t, event.Error, expected)
	require.ErrorIs(t, receive(t, native), expected)

	backendDown.Store(false)
	require.NoError(t, job.Job().RunNow())
	require.Equal(t, JobStarted, receive(t, events).Type)
	require.Equal(t, JobSucceeded, receive(t, events).Type)
}

// faultPolicyStore exercises the claim backend error path.
type faultPolicyStore struct{ err error }

// Add returns a claim backend failure.
func (s faultPolicyStore) Add(context.Context, string, []byte, time.Duration) (bool, error) {
	return false, s.err
}

// TestPolicyValidationAndClaimErrors verifies invalid configurations and backend failures fail closed.
func TestPolicyValidationAndClaimErrors(t *testing.T) {
	ctx := context.Background()
	store := cache.NewMemoryStore(ctx)
	s, native := nativePolicyScheduler()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	key := func(context.Context) (string, error) { return "date", nil }
	task := func(context.Context) error { return nil }
	require.ErrorContains(t, s.RunIf(nil).Error(), "requires a condition")
	require.ErrorContains(t, s.OncePerOccurrence(nil, time.Minute, key).Error(), "are required")
	require.ErrorContains(t, s.OncePerOccurrence(store, 0, key).Error(), "are required")
	require.ErrorContains(t, s.OncePerOccurrence(store, time.Minute, nil).Error(), "are required")
	require.ErrorContains(t, s.EveryMinute().OncePerOccurrence(store, time.Minute, key).Do(task).Error(), "an explicit job name")
	_, err := NewCachePauseStore(store, "", time.Minute)
	require.ErrorContains(t, err, "positive TTL")

	backendErr := errors.New("claim failed")
	badKey := errors.New("key unavailable")
	policy := occurrencePolicy{store: store, ttl: time.Minute, key: func(context.Context) (string, error) { return "", badKey }}
	_, err = policy.claim(ctx, "report")
	require.ErrorIs(t, err, badKey)
	policy.key = func(context.Context) (string, error) { return "", nil }
	_, err = policy.claim(ctx, "report")
	require.ErrorContains(t, err, "occurrence ID")
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	policy.key = key
	_, err = policy.claim(canceled, "report")
	require.ErrorIs(t, err, context.Canceled)

	events := make(chan JobEvent, 2)
	s.Observe(JobObserverFunc(func(_ context.Context, e JobEvent) { events <- e }))
	job := s.EveryMinute().Name("report").OncePerOccurrence(faultPolicyStore{err: backendErr}, time.Minute, key).Do(task)
	require.NoError(t, job.Error())
	require.NoError(t, job.Job().RunNow())
	event := receive(t, events)
	require.Equal(t, string(JobSkipOccurrence), event.Reason)
	require.ErrorIs(t, event.Error, backendErr)
	require.ErrorIs(t, receive(t, native), backendErr)
}

// TestSharedPausePropagatesAcrossSchedulers verifies pause, status, manual override, and resume.
func TestSharedPausePropagatesAcrossSchedulers(t *testing.T) {
	store := cache.NewMemoryStore(context.Background())
	makeScheduler := func() *Scheduler {
		pause, err := NewCachePauseStore(store, "reports", time.Hour)
		require.NoError(t, err)
		s := New().WithPauseStore(pause)
		t.Cleanup(func() { require.NoError(t, s.Stop()) })
		return s
	}
	left, right := makeScheduler(), makeScheduler()
	events := make(chan JobEvent, 6)
	right.Observe(JobObserverFunc(func(_ context.Context, e JobEvent) { events <- e }))
	job := right.EveryMinute().Do(func(context.Context) error { return nil })
	require.NoError(t, job.Error())
	require.NoError(t, left.PauseAll())
	require.True(t, right.IsPausedAll())
	require.True(t, right.Admin().ListSchedules()[0].Paused)
	require.NoError(t, job.Job().RunNow())
	require.Equal(t, string(JobSkipPaused), receive(t, events).Reason)

	require.NoError(t, right.Admin().RestartSchedule(job.Job().ID().String()))
	require.Equal(t, JobStarted, receive(t, events).Type)
	require.Equal(t, JobSucceeded, receive(t, events).Type)

	require.NoError(t, left.ResumeAll())
	require.False(t, right.IsPausedAll())
	require.NoError(t, job.Job().RunNow())
	require.Equal(t, JobStarted, receive(t, events).Type)
	require.Equal(t, JobSucceeded, receive(t, events).Type)
}

// failingPauseStore reports an unavailable shared flag.
type failingPauseStore struct{ err error }

// Paused returns the shared flag read failure.
func (s failingPauseStore) Paused(context.Context) (bool, error) { return false, s.err }

// SetPaused returns the shared flag update failure.
func (s failingPauseStore) SetPaused(context.Context, bool) error { return s.err }

// TestSharedPauseFailureDoesNotStartWork verifies visibility and fail-closed dispatch.
func TestSharedPauseFailureDoesNotStartWork(t *testing.T) {
	unavailable := errors.New("pause backend unavailable")
	s, native := nativePolicyScheduler()
	s.WithPauseStore(failingPauseStore{err: unavailable})
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	require.True(t, s.IsPausedAll())
	require.ErrorIs(t, s.PauseAll(), unavailable)
	require.ErrorIs(t, s.ResumeAll(), unavailable)
	events := make(chan JobEvent, 2)
	s.Observe(JobObserverFunc(func(_ context.Context, e JobEvent) { events <- e }))
	job := s.EveryMinute().Do(func(context.Context) error { return nil })
	require.NoError(t, job.Error())
	require.NoError(t, job.Job().RunNow())
	event := receive(t, events)
	require.Equal(t, string(JobSkipPaused), event.Reason)
	require.ErrorIs(t, event.Error, unavailable)
	require.ErrorIs(t, receive(t, native), unavailable)

	require.NoError(t, s.PauseJob(job.Job().ID()))
	require.NoError(t, job.Job().RunNow())
	local := receive(t, events)
	require.Equal(t, string(JobSkipPaused), local.Reason)
	require.NoError(t, local.Error)
}

// TestCancellationDuringRunConditionPreservesOccurrence verifies no claim is consumed after shutdown.
func TestCancellationDuringRunConditionPreservesOccurrence(t *testing.T) {
	s := New()
	entered := make(chan struct{}, 1)
	events := make(chan JobEvent, 2)
	s.Observe(JobObserverFunc(func(_ context.Context, e JobEvent) { events <- e }))
	store := cache.NewMemoryStore(context.Background())
	var called atomic.Bool
	job := s.EveryMinute().Name("reports").RunIf(func(ctx context.Context) (bool, error) {
		entered <- struct{}{}
		<-ctx.Done()
		return true, nil
	}).OncePerOccurrence(store, time.Minute, func(context.Context) (string, error) {
		called.Store(true)
		return "period", nil
	}).Do(func(context.Context) error { return nil })
	require.NoError(t, job.Error())
	require.NoError(t, job.Job().RunNow())
	receive(t, entered)
	require.NoError(t, s.Stop())
	event := receive(t, events)
	require.Equal(t, string(JobSkipCanceled), event.Reason)
	require.ErrorIs(t, event.Error, context.Canceled)
	require.False(t, called.Load())
}

// TestPolicyRejectsNullCache verifies the opt-out driver cannot acknowledge coordination writes.
func TestPolicyRejectsNullCache(t *testing.T) {
	store := cache.NewNullStore(context.Background())
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	job := s.EveryMinute().Name("reports").OncePerOccurrence(store, time.Minute, func(context.Context) (string, error) {
		return "period", nil
	}).Do(func(context.Context) error { return nil })
	require.ErrorContains(t, job.Error(), "null cache cannot retain occurrence claims")
	require.Nil(t, job.Job())
	pause, err := NewCachePauseStore(store, "reports", time.Minute)
	require.ErrorContains(t, err, "null cache cannot retain shared pause state")
	require.Nil(t, pause)
}

// TestCancellationDuringConditionSkipsBeforeHook verifies cancellation even without an occurrence policy.
func TestCancellationDuringConditionSkipsBeforeHook(t *testing.T) {
	s := New()
	entered := make(chan struct{}, 1)
	events := make(chan JobEvent, 2)
	hooks := make(chan struct{}, 1)
	s.Observe(JobObserverFunc(func(_ context.Context, e JobEvent) { events <- e }))
	job := s.EveryMinute().RunIf(func(ctx context.Context) (bool, error) {
		entered <- struct{}{}
		<-ctx.Done()
		return true, nil
	}).Before(func(context.Context) {
		hooks <- struct{}{}
	}).Do(func(context.Context) error { return nil })
	require.NoError(t, job.Error())
	require.NoError(t, job.Job().RunNow())
	receive(t, entered)
	require.NoError(t, s.Stop())
	event := receive(t, events)
	require.Equal(t, JobSkipped, event.Type)
	require.Equal(t, string(JobSkipCanceled), event.Reason)
	require.ErrorIs(t, event.Error, context.Canceled)
	require.Empty(t, hooks)
}

// TestCanceledPolicyContextStopsCallbacks verifies canceled jobs stop before additional policy callbacks.
func TestCanceledPolicyContextStopsCallbacks(t *testing.T) {
	for _, test := range []struct {
		name          string
		cancelAt      int32
		wantCallbacks int32
	}{
		{name: "during decoration", cancelAt: 0, wantCallbacks: 0},
		{name: "during first condition", cancelAt: 1, wantCallbacks: 1},
		{name: "during last condition", cancelAt: 2, wantCallbacks: 2},
		{name: "during occurrence ID lookup", cancelAt: 3, wantCallbacks: 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := New()
			t.Cleanup(func() { require.NoError(t, s.Stop()) })
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			s.WithTaskContextDecorator(func(context.Context) context.Context {
				if test.cancelAt == 0 {
					cancel()
				}
				return ctx
			})
			events := make(chan JobEvent, 2)
			s.Observe(JobObserverFunc(func(_ context.Context, e JobEvent) { events <- e }))
			var callbacks atomic.Int32
			callback := func() {
				if callbacks.Add(1) == test.cancelAt {
					cancel()
				}
			}
			job := s.EveryMinute().Name("reports").
				RunIf(func(ctx context.Context) (bool, error) {
					callback()
					return ctx.Err() == nil, ctx.Err()
				}).
				RunIf(func(context.Context) (bool, error) {
					callback()
					return true, nil
				}).
				OncePerOccurrence(cache.NewMemoryStore(ctx), time.Minute, func(context.Context) (string, error) {
					callback()
					return "period", nil
				}).
				Do(func(context.Context) error {
					callback()
					return nil
				})
			require.NoError(t, job.Error())
			require.NoError(t, job.Job().RunNow())
			event := receive(t, events)
			require.Equal(t, string(JobSkipCanceled), event.Reason)
			require.ErrorIs(t, event.Error, context.Canceled)
			require.Equal(t, test.wantCallbacks, callbacks.Load())
		})
	}
}
