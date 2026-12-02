package main

import (
	"context"
	"fmt"
	"github.com/goforj/cache"
	"github.com/goforj/scheduler/v2"
	"time"
)

func main() {
	// OncePerOccurrence keeps one claim for a named job and caller-supplied occurrence ID.
	// All replicas must return the same ID for the same logical occurrence and share the store.
	// Retain claims longer than the maximum duplicate arrival window. Manual admin runs bypass claims.

	// Example: claim a daily reporting period
	schedule := scheduler.New()
	defer schedule.Stop()
	store := cache.NewMemoryStore(context.Background())
	job := schedule.DailyAt("09:00").Timezone("UTC").Name("reports:daily").
		OncePerOccurrence(store, 48*time.Hour, func(context.Context) (string, error) {
			// Use the reporting date in UTC as the occurrence ID.
			return time.Now().UTC().Format(time.DateOnly), nil
		}).Do(func(context.Context) error { return nil })
	if err := job.Error(); err != nil {
		fmt.Println(err)
	}
}
