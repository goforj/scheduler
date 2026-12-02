package scheduler

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/google/uuid"
)

// manualRunAdmissionTimeout bounds resources when native policies never admit a one-time job.
const manualRunAdmissionTimeout = time.Minute

// manualRunTag keeps temporary native jobs out of Scheduler's recurring-job views.
const manualRunTag = "goforj:scheduler:internal:manual-run"

// isManualJob identifies an internal job from its native snapshot.
func isManualJob(job gocron.Job) bool {
	return slices.Contains(job.Tags(), manualRunTag)
}

// restart submits a separate invocation to gocron so global execution policy
// and locks still apply without temporarily unpausing any recurring work.
func (s *Scheduler) restart(job gocron.Job, run *scheduledRun, timeout time.Duration) error {
	id := uuid.New()
	pending, cancel := context.WithCancel(s.state.lifecycle)
	var claimed atomic.Bool
	// Only admission, lock rejection, or expiry can resolve a request.
	claim := func() bool {
		if !claimed.CompareAndSwap(false, true) {
			return false
		}
		cancel()
		return true
	}

	opts := append(slices.Clone(run.options),
		gocron.WithIdentifier(id),
		gocron.WithLimitedRuns(1),
		gocron.WithName(job.Name()),
		gocron.WithTags(append(slices.Clone(job.Tags()), manualRunTag)...),
	)
	if run.locker != nil {
		opts = append(opts, gocron.WithDistributedJobLocker(LockerFunc(func(ctx context.Context, name string) (gocron.Lock, error) {
			lock, err := run.locker.Lock(ctx, name)
			if err != nil && claim() {
				_ = s.s.RemoveJob(id)
				run.skipWithError(context.WithoutCancel(ctx), JobSkipLock, err)
			}
			return lock, err
		})))
	}
	task := gocron.NewTask(func(ctx context.Context) error {
		if !claim() {
			return nil
		}
		// The native queue can outlive the recurring job that supplied the task.
		if s.state.registeredRun(run.id) != run {
			run.skipWithError(ctx, JobSkipCanceled, gocron.ErrJobNotFound)
			return nil
		}
		return run.execute(ctx, true)
	})
	_, err := s.state.register(s.s, gocron.OneTimeJob(gocron.OneTimeJobStartImmediately()), task, opts...)
	if err != nil {
		cancel()
		if errors.Is(err, gocron.ErrWithStartDateTimePast) {
			return fmt.Errorf("register manual run with a fixed global start date: use gocron.WithStartDateTimePast: %w", err)
		}
		return err
	}
	deadline, stop := context.WithTimeout(pending, timeout)
	context.AfterFunc(deadline, func() {
		defer stop()
		if deadline.Err() == context.DeadlineExceeded && claim() {
			_ = s.s.RemoveJob(id)
			run.skipWithError(context.Background(), JobSkipAdmission, context.DeadlineExceeded)
		}
	})
	return nil
}
