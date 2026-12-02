package main

import "github.com/goforj/scheduler/v2"

func main() {
	// Timezone sets the zone used by this job’s cron expression and calendar filters.

	// Example: tag jobs with a timezone
	scheduler.New().Timezone("America/New_York").Daily()
}
