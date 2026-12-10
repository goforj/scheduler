package main

import "goforj.dev/scheduler/v2"

func main() {
	// Between limits the job to run between the provided HH:MM times (inclusive).

	// Example: allow execution during business hours
	scheduler.New().Between("09:00", "17:00").EveryMinute()
}
