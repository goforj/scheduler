package main

import (
	"context"
	"fmt"
	"github.com/goforj/scheduler/v2"
	"time"
)

func main() {
	// RestartSchedule queues one immediate run of the selected job. For Scheduler
	// jobs, this run bypasses pauses and calendar filters without changing them.
	// Global execution limits and job locks still apply. The request expires if
	// the scheduler cannot admit it within one minute. Job events report job-level
	// lock rejection, cancellation, and admission timeout. For scheduler-wide
	// lock rejection, use gocron's AfterLockError listener.

	// Example: run a job once now
	schedule := scheduler.New()
	defer schedule.Stop()
	done := make(chan struct{})
	job := schedule.EveryDuration(time.Hour).Name("reports:generate").Do(func(context.Context) error {
		fmt.Println("report generated")
		// Output: report generated
		close(done)
		return nil
	})
	if err := job.Error(); err != nil {
		fmt.Println(err)
		return
	}
	if err := schedule.Admin().RestartSchedule(job.Job().ID().String()); err != nil {
		fmt.Println(err)
		return
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		fmt.Println("manual run timed out")
	}
}
