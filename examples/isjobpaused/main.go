package main

import (
	"context"
	"fmt"
	"github.com/goforj/scheduler/v2"
)

func main() {
	// IsJobPaused reports whether a specific job is paused.

	// Example: inspect one schedule's pause
	schedule := scheduler.New()
	defer schedule.Stop()
	job := schedule.EveryMinute().Name("reports:generate").Do(func(context.Context) error { return nil })
	if err := job.Error(); err != nil {
		fmt.Println(err)
		return
	}
	id := job.Job().ID()
	if err := schedule.PauseJob(id); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(schedule.IsJobPaused(id))
	// Output: true
}
