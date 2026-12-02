package main

import (
	"context"
	"github.com/go-co-op/gocron/v2"
	"github.com/goforj/scheduler/v2"
)

func main() {
	// WithoutOverlappingWithLocker ensures the job does not run concurrently across distributed systems using the provided locker.
	// Give the job the same explicit name on each scheduler instance.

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
