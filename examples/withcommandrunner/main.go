package main

import (
	"context"
	"fmt"
	"github.com/goforj/scheduler/v2"
)

func main() {
	// WithCommandRunner sets the default runner when called on Scheduler.
	// Call it on a job builder to override the runner for that registration.

	// Example: configure a runner for command jobs
	schedule := scheduler.New()
	defer schedule.Stop()
	schedule.WithCommandRunner(scheduler.CommandRunnerFunc(func(_ context.Context, exe string, args []string) error {
		fmt.Println(exe, args)
		return nil
	}))
}
