package main

import (
	"context"
	"github.com/goforj/scheduler/v2"
)

func main() {
	// Unlock invokes the underlying function.

	// Example: invoke unlock on an adapted lock
	lock := scheduler.LockFunc(func(context.Context) error { return nil })
	_ = lock.Unlock(context.Background())
}
