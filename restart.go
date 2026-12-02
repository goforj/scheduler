package scheduler

import (
	"context"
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
func (s *Scheduler) restart(job gocron.Job, run *scheduledRun) error {
	id := uuid.New()
	cleanup := func() { _ = s.s.RemoveJob(id) }
	var claimed atomic.Bool
	timer := time.AfterFunc(manualRunAdmissionTimeout, func() {
		if claimed.CompareAndSwap(false, true) {
			cleanup()
		}
	})
	task := func(ctx context.Context) {
		if !claimed.CompareAndSwap(false, true) {
			return
		}
		defer cleanup()
		timer.Stop()
		run.execute(ctx, true)
	}
	opts := append(slices.Clone(run.options),
		gocron.WithIdentifier(id),
		gocron.WithName(job.Name()),
		gocron.WithTags(append(slices.Clone(job.Tags()), manualRunTag)...),
	)
	_, err := s.s.NewJob(gocron.OneTimeJob(gocron.OneTimeJobStartImmediately()), gocron.NewTask(task), opts...)
	if err != nil {
		timer.Stop()
	}
	return err
}
