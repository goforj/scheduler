package main

import (
	"context"
	"fmt"
	"github.com/go-co-op/gocron/v2"
	"github.com/goforj/scheduler/v2"
)

func main() {
	// NewJobBuilder creates a builder for a caller-owned scheduler adapter.

	// Example: register a job on a caller-owned scheduler
	native, err := gocron.NewScheduler()
	if err != nil {
		fmt.Println(err)
		return
	}
	defer native.Shutdown()

	job := scheduler.NewJobBuilder(native).EveryMinute().Do(func(context.Context) error { return nil })
	if err := job.Error(); err != nil {
		fmt.Println(err)
		return
	}
	native.Start()
}
