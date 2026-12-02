package main

import "github.com/goforj/scheduler/v2"

func main() {
	// Weekends limits task execution to Saturday and Sunday. The job registers on any day.

	// Example: weekend-only execution
	scheduler.New().Weekends().DailyAt("10:00")
}
