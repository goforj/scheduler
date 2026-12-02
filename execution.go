package scheduler

import (
	"context"
	"sync"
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
	now            func() time.Time
	location       *time.Location
	withoutOverlap bool
	options        []gocron.JobOption
	execution      sync.Mutex
}

// execute keeps the task on the scheduler's worker for the entire invocation.
func (r *scheduledRun) execute(ctx context.Context, manual bool) {
	if r.withoutOverlap {
		if !r.execution.TryLock() {
			r.skip(ctx, JobSkipOverlap)
			return
		}
		defer r.execution.Unlock()
	}
	if decorate := r.state.contextDecorator(); decorate != nil {
		if decorated := decorate(ctx); decorated != nil {
			ctx = decorated
		}
	}
	if !manual && r.state.isExecutionPaused(r.id) {
		r.skip(ctx, JobSkipPaused)
		return
	}
	if !manual && len(r.filters) > 0 {
		now := r.now().In(r.location)
		for _, allowed := range r.filters {
			if !allowed(now) {
				r.skip(ctx, JobSkipCalendar)
				return
			}
		}
	}

	event := JobEvent{
		Type: JobStarted, JobID: r.id, Name: r.name, TargetKind: r.targetKind,
		Attempt: r.state.nextAttempt(r.id), OccurredAt: time.Now(),
	}
	r.state.emit(ctx, event)

	if r.hooks.Before != nil {
		r.hooks.Before(ctx)
	}
	err := r.task(ctx)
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
}

// skip reports a suppressed run without consuming an attempt number.
func (r *scheduledRun) skip(ctx context.Context, reason JobSkipReason) {
	r.state.emit(ctx, JobEvent{
		Type: JobSkipped, JobID: r.id, Name: r.name, TargetKind: r.targetKind,
		Reason: string(reason), OccurredAt: time.Now(),
	})
}
