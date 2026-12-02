package main

import (
	"context"
	"fmt"
	"github.com/goforj/scheduler/v2"
)

func main() {
	// ListSchedules returns a stable UI-friendly snapshot of the configured schedules.

	// Example: list schedules for an operations view
	schedule := scheduler.New()
	defer schedule.Stop()
	job := schedule.EveryMinute().Name("reports:generate").Do(func(context.Context) error { return nil })
	if err := job.Error(); err != nil {
		fmt.Println(err)
		return
	}
	for _, info := range schedule.Admin().ListSchedules() {
		fmt.Println(info.Name)
		// Output: reports:generate
	}
}
