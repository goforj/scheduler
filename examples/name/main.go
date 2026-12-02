package main

import "github.com/goforj/scheduler/v2"

func main() {
	// Name sets the job name used in diagnostics and as the distributed lock key.
	// Command and Exec default to the command or executable name.

	// Example: label a job for logging
	scheduler.New().Name("cache:refresh").HourlyAt(15)
}
