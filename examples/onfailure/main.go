package main

import (
	"context"
	"goforj.dev/scheduler/v2"
)

func main() {
	// OnFailure sets a hook to run after failed task execution.

	// Example: record failures
	scheduler.New().OnFailure(func(context.Context, error) {}).Daily()
}
