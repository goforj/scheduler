package main

import "github.com/goforj/scheduler/v2"

func main() {
	// RunInBackground is retained for source compatibility. The scheduler already
	// runs tasks asynchronously and tracks them through completion for shutdown and locks.

	// Example: schedule a command
	scheduler.New().RunInBackground().DailyAt("03:00").Command("reports:generate")
}
