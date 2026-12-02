package main

import (
	"context"
	"github.com/goforj/scheduler/v2"
)

func main() {
	// JobMetadata returns a detached copy of tracked metadata for registered jobs.

	// Example: inspect scheduled jobs
	b := scheduler.New().EverySecond().Do(func(context.Context) error { return nil })
	for id, meta := range b.JobMetadata() {
		_ = id
		_ = meta.Name
	}
}
