package main

import (
	"fmt"
	"github.com/goforj/scheduler/v2"
)

func main() {
	// GocronScheduler exposes the native scheduler API for advanced integration.
	// A job replaced through Update becomes a native job and loses its fluent execution policy.

	// Example: inspect the native scheduler queue
	schedule := scheduler.New()
	defer schedule.Stop()
	native := schedule.GocronScheduler()
	fmt.Println(native.JobsWaitingInQueue())
	// Output: 0
}
