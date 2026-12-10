package main

import "goforj.dev/scheduler/v2"

func main() {
	// Every schedules a job to run every X seconds, minutes, or hours.

	// Example: fluently choose an interval
	scheduler.New().Every(10).Minutes()
}
