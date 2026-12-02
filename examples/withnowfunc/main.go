package main

import (
	"github.com/goforj/scheduler/v2"
	"time"
)

func main() {
	// WithNowFunc sets the default calendar clock when called on Scheduler.
	// Call it on a job builder to override the calendar clock for that registration.

	// Example: freeze time for predicates
	fixed := func() time.Time { return time.Unix(0, 0) }
	scheduler.New().WithNowFunc(fixed)
}
