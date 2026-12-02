package main

import (
	"context"
	"github.com/goforj/scheduler/v2"
)

func main() {
	// WithTaskContextDecorator sets the decorator for subsequent task invocations.
	// The task keeps native cancellation and deadlines. Derive from the supplied
	// context to carry existing values forward. Returning nil preserves it as is.

	// Example: attach a value to each task context
	schedule := scheduler.New()
	defer schedule.Stop()
	type contextKey string
	const serviceKey contextKey = "service"
	schedule.WithTaskContextDecorator(func(ctx context.Context) context.Context {
		return context.WithValue(ctx, serviceKey, "reporting")
	})
}
