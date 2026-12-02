package main

import "github.com/goforj/scheduler/v2"

func main() {
	// Exec runs an external executable with variadic args.
	// The job context and a ten-minute timeout bound the run.

	// Example: run a system executable on schedule
	scheduler.New().Cron("0 0 * * *").Exec("/usr/bin/env", "echo", "hello")
}
