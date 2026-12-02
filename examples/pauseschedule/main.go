package main

import (
	"context"
	"fmt"
	"github.com/goforj/scheduler/v2"
)

func main() {
	// PauseSchedule pauses a fluent schedule by ID. Native jobs return errors.ErrUnsupported.

	// Example: pause one schedule
	schedule := scheduler.New()
	defer schedule.Stop()
	job := schedule.EveryMinute().Name("reports:generate").Do(func(context.Context) error { return nil })
	if err := job.Error(); err != nil {
		fmt.Println(err)
		return
	}
	if err := schedule.Admin().PauseSchedule(job.Job().ID().String()); err != nil {
		fmt.Println(err)
	}
}
