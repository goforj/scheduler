package main

import (
	"github.com/goforj/scheduler/v2"
	"time"
)

func main() {
	// Days limits the job to a specific set of weekdays from Sunday through Saturday.

	// Example: pick custom weekdays
	scheduler.New().Days(time.Monday, time.Wednesday, time.Friday).DailyAt("07:00")
}
