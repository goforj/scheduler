package main

import (
	"context"
	"fmt"
	"github.com/goforj/scheduler/v2"
	"time"
)

func main() {
	// EveryDuration schedules a duration-based interval job builder.

	// Example: schedule a polling interval
	schedule := scheduler.New()
	defer schedule.Stop()
	job := schedule.EveryDuration(90 * time.Second).Do(func(context.Context) error { return nil })
	if err := job.Error(); err != nil {
		fmt.Println(err)
	}
}
