package scheduler

import (
	"context"
	"fmt"
	"time"

	"github.com/go-co-op/gocron/v2"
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
//		panic(err)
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
	return s.s.Shutdown()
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
	return s.s.Shutdown()
}

// Jobs returns scheduled jobs from the underlying scheduler.
// @group Diagnostics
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
func (s *Scheduler) EveryDuration(interval time.Duration) *JobBuilder {
	return s.newJobBuilder().every(interval)
}

// Cron starts a new registration for a cron job.
func (s *Scheduler) Cron(expr string) *JobBuilder {
	return s.newJobBuilder().Cron(expr)
}

// GocronScheduler returns the underlying gocron scheduler for advanced integration.
// Prefer the fluent scheduler API for typical use-cases.
// @group Interop
func (s *Scheduler) GocronScheduler() gocron.Scheduler {
	return s.s
}

// WithTaskContextDecorator sets the decorator for subsequent task invocations.
// Derive from the provided context to keep shutdown cancellation. Returning nil
// preserves the original context.
func (s *Scheduler) WithTaskContextDecorator(decorator func(context.Context) context.Context) *Scheduler {
	s.JobBuilder.state.setDecorator(decorator)
	return s
}

// newJobBuilder creates an isolated job builder that shares runtime state.
func (s *Scheduler) newJobBuilder() *JobBuilder {
	return newJobBuilderWithState(s.s, s.JobBuilder.state)
}
