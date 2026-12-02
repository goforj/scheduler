package main

import (
	"context"
	"fmt"
	"github.com/goforj/cache"
	"github.com/goforj/scheduler/v2"
	"time"
)

func main() {
	// NewCachePauseStore creates a shared pause flag that expires after ttl.
	// Use the same storage-capable cache backend, prefix, and key on every scheduler replica.
	// Use a persistent PauseStore implementation for a pause that must remain until resumed.

	// Example: configure a pause flag on a cache store
	store := cache.NewMemoryStore(context.Background())
	pause, err := scheduler.NewCachePauseStore(store, "reporting", 30*time.Minute)
	if err != nil {
		fmt.Println(err)
		return
	}
	if err := pause.SetPaused(context.Background(), true); err != nil {
		fmt.Println(err)
	}
}
