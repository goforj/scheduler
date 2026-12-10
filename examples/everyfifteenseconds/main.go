package main

import (
	"context"
	"goforj.dev/scheduler/v2"
)

func main() {
	// EveryFifteenSeconds schedules the job to run every 15 seconds.

	// Example: run at fifteen-second cadence
	scheduler.New().EveryFifteenSeconds().Do(func(context.Context) error { return nil })
}
