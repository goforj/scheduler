package main

import (
	"context"
	"github.com/go-co-op/gocron/v2"
	"github.com/goforj/scheduler/v2"
)

func main() {
	// WithoutOverlappingWithLocker prevents concurrent runs while the shared lease is held.
	// Give the job the same explicit name on each scheduler instance. An unnamed
	// function job defaults to its handler identity unless a native name is configured.
	// A nil locker fails registration. Use WithoutOverlapping for in-process protection.

	// Example: use a distributed locker
	locker := scheduler.LockerFunc(func(ctx context.Context, key string) (gocron.Lock, error) {
		return scheduler.LockFunc(func(context.Context) error { return nil }), nil
	})

	scheduler.New().
		Name("reports:generate").
		WithoutOverlappingWithLocker(locker).
		EveryMinute().
		Do(func(context.Context) error { return nil })
}
