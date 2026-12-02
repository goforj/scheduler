package main

import "github.com/goforj/scheduler/v2"

func main() {
	// Weekdays limits task execution to Monday through Friday. The job registers on any day.

	// Example: weekday-only execution
	scheduler.New().Weekdays().DailyAt("09:00")
}
