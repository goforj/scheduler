package main

import "goforj.dev/scheduler/v2"

func main() {
	// Monthly schedules the job to run on the first day of each month at midnight.

	// Example: first-of-month billing
	scheduler.New().Monthly()
}
