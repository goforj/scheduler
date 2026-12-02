package main

import (
	"context"
	"github.com/goforj/scheduler/v2"
	"os"
)

func main() {
	// RunIf evaluates a condition before each invocation, including manual runs.
	// Every condition must succeed. Return an error to skip the run and report the failure.
	// Conditions must be safe for concurrent use if the job allows overlapping runs.

	// Example: check application readiness for every run
	schedule := scheduler.New()
	defer schedule.Stop()
	schedule.EveryMinute().RunIf(func(ctx context.Context) (bool, error) {
		_, err := os.Stat("reports.csv")
		if os.IsNotExist(err) {
			return false, nil
		}
		return err == nil, err
	}).Do(func(context.Context) error { return nil })
}
