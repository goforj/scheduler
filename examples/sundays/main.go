package main

import "goforj.dev/scheduler/v2"

func main() {
	// Sundays limits the job to Sundays.

	// Example: run only on Sundays
	scheduler.New().Sundays().DailyAt("09:00")
}
