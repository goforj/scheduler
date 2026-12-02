package main

import "github.com/goforj/scheduler/v2"

func main() {
	// Command executes the current binary with the given subcommand and variadic args.
	// Use Exec for arbitrary executables. The job context and a ten-minute timeout bound the run.

	// Example: run a CLI subcommand on schedule
	scheduler.New().Cron("0 0 * * *").Command("jobs:purge", "--force")
}
