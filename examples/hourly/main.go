package main

import (
	"context"
	"goforj.dev/scheduler/v2"
)

func main() {
	// Hourly schedules the job to run every hour.

	// Example: run something hourly
	scheduler.New().Hourly().Do(func(context.Context) error { return nil })
}
