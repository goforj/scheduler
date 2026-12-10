package main

import "goforj.dev/scheduler/v2"

func main() {
	// Thursdays limits the job to Thursdays.

	// Example: run only on Thursdays
	scheduler.New().Thursdays().DailyAt("09:00")
}
