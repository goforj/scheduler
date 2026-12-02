package main

import (
	"context"
	"fmt"
	"github.com/goforj/scheduler/v2"
)

func main() {
	// ResumeSchedule resumes a fluent schedule by ID. Native jobs return errors.ErrUnsupported.

	// Example: resume a paused schedule
	schedule := scheduler.New()
	defer schedule.Stop()
	job := schedule.EveryMinute().Name("reports:generate").Do(func(context.Context) error { return nil })
	if err := job.Error(); err != nil {
		fmt.Println(err)
		return
	}
	admin := schedule.Admin()
	id := job.Job().ID().String()
	if err := admin.PauseSchedule(id); err != nil {
		fmt.Println(err)
		return
	}
	if err := admin.ResumeSchedule(id); err != nil {
		fmt.Println(err)
	}
}
