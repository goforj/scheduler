package main

import (
	"context"
	"fmt"
	"github.com/goforj/scheduler/v2"
)

func main() {
	// Jobs returns scheduled jobs from the underlying scheduler.

	// Example: list native job names
	schedule := scheduler.New()
	defer schedule.Stop()
	job := schedule.EveryMinute().Name("reports:generate").Do(func(context.Context) error { return nil })
	if err := job.Error(); err != nil {
		fmt.Println(err)
		return
	}
	for _, entry := range schedule.Jobs() {
		fmt.Println(entry.Name())
		// Output: reports:generate
	}
}
