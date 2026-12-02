package scheduler

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/google/uuid"
)

// scheduledRun contains the execution policy captured when a job was registered.
type scheduledRun struct {
	id             uuid.UUID
	name           string
	targetKind     string
	state          *runtimeState
	task           func(context.Context) error
	hooks          taskHooks
	filters        []func(time.Time) bool
	checks         []func(context.Context) (bool, error)
	occurrence     *occurrencePolicy
	now            func() time.Time
	location       *time.Location
	withoutOverlap bool
	locker         gocron.Locker
	options        []gocron.JobOption
	execution      sync.Mutex
	attempts       atomic.Int64
}

// execute keeps the task on the scheduler's worker for the entire invocation.
func (r *scheduledRun) execute(ctx context.Context, manual bool) error {
	if err := ctx.Err(); err != nil {
		r.skipWithError(ctx, JobSkipCanceled, err)
		return nil
	}
	if r.withoutOverlap {
		if !r.execution.TryLock() {
			r.skip(ctx, JobSkipOverlap)
			return nil
		}
		defer r.execution.Unlock()
	}
	if !manual {
		paused, err := r.state.executionPause(ctx, r.id)
		if paused || err != nil {
			r.skipWithError(ctx, JobSkipPaused, err)
			return err
		}
	}
	if !manual && len(r.filters) > 0 {
		now := r.now().In(r.location)
		for _, allowed := range r.filters {
			if !allowed(now) {
				r.skip(ctx, JobSkipCalendar)
				return nil
			}
		}
	}

	nativeCtx := ctx
	if decorate := r.state.contextDecorator(); decorate != nil {
		decorated := decorate(ctx)
		if err := ctx.Err(); err != nil {
			r.skipWithError(ctx, JobSkipCanceled, err)
			return nil
		}
		if decorated != nil {
			taskCtx, release := withTaskContext(ctx, decorated)
			defer release()
			ctx = taskCtx
		}
	}

	if err := taskContextError(nativeCtx, ctx); err != nil {
		r.skipWithError(ctx, JobSkipCanceled, err)
		return nil
	}

	for _, check := range r.checks {
		allowed, err := check(ctx)
		if canceled := taskContextError(nativeCtx, ctx); canceled != nil {
			r.skipWithError(ctx, JobSkipCanceled, canceled)
			return nil
		}
		if !allowed || err != nil {
			r.skipWithError(ctx, JobSkipCondition, err)
			return err
		}
	}
	if !manual && r.occurrence != nil {
		claimed, err := r.occurrence.claim(ctx, r.name)
		if canceled := taskContextError(nativeCtx, ctx); canceled != nil {
			r.skipWithError(ctx, JobSkipCanceled, canceled)
			return nil
		}
		if !claimed || err != nil {
			r.skipWithError(ctx, JobSkipOccurrence, err)
			return err
		}
	}

	event := JobEvent{
		Type: JobStarted, JobID: r.id, Name: r.name, TargetKind: r.targetKind,
		Attempt: int(r.attempts.Add(1)), OccurredAt: time.Now(),
	}
	r.state.emit(ctx, event)

	// Observers and hooks can run while the native job is being stopped.
	err := taskContextError(nativeCtx, ctx)
	if err == nil && r.hooks.Before != nil {
		r.hooks.Before(ctx)
		err = taskContextError(nativeCtx, ctx)
	}
	if err == nil {
		err = r.task(ctx)
	}
	finished := time.Now()
	event.Duration = finished.Sub(event.OccurredAt)
	event.OccurredAt = finished
	if err != nil {
		event.Type, event.Error = JobFailed, err
		if r.hooks.OnFailure != nil {
			r.hooks.OnFailure(ctx, err)
		}
	} else {
		event.Type = JobSucceeded
		if r.hooks.OnSuccess != nil {
			r.hooks.OnSuccess(ctx)
		}
	}
	r.state.emit(ctx, event)
	if r.hooks.After != nil {
		r.hooks.After(ctx)
	}
	return err
}

// withTaskContext preserves native cancellation and deadlines alongside decorator values.
func withTaskContext(native, decorated context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(decorated)
	stop := context.AfterFunc(native, func() { cancel(context.Cause(native)) })
	cancelDeadline := func() {}
	if deadline, ok := native.Deadline(); ok {
		ctx, cancelDeadline = context.WithDeadline(ctx, deadline)
	}
	return ctx, func() {
		stop()
		cancelDeadline()
		cancel(nil)
	}
}

// taskContextError checks shutdown and any cancellation added by a decorator.
func taskContextError(nativeCtx, taskCtx context.Context) error {
	if err := nativeCtx.Err(); err != nil {
		return err
	}
	return taskCtx.Err()
}

// skip reports a suppressed run without consuming an attempt number.
func (r *scheduledRun) skip(ctx context.Context, reason JobSkipReason) {
	r.skipWithError(ctx, reason, nil)
}

// skipWithError records why native admission or task execution was suppressed.
func (r *scheduledRun) skipWithError(ctx context.Context, reason JobSkipReason, err error) {
	r.state.emit(ctx, JobEvent{
		Type: JobSkipped, JobID: r.id, Name: r.name, TargetKind: r.targetKind,
		Reason: string(reason), Error: err, OccurredAt: time.Now(),
	})
}
