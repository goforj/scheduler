package main

import (
	"context"
	"fmt"
	"github.com/goforj/cache"
	"github.com/goforj/scheduler/v2"
	"time"
)

func main() {
	// WithPauseStore shares PauseAll and ResumeAll across replicas using store.
	// Configure it before registering jobs. A nil store selects the in-process flag.
	// If a shared flag cannot be read, recurring runs are skipped until it is readable.

	// Example: share a pause flag backed by Cache
	store := cache.NewMemoryStore(context.Background())
	pause, err := scheduler.NewCachePauseStore(store, "reporting", time.Hour)
	if err != nil {
		fmt.Println(err)
		return
	}
	schedule := scheduler.New().WithPauseStore(pause)
	defer schedule.Stop()
	if err := schedule.PauseAll(); err != nil {
		fmt.Println(err)
	}
}
