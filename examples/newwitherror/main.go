package main

import (
	"fmt"
	"goforj.dev/scheduler/v2"
	"os"
)

// run demonstrates NewWithError.
func run() error {
	// NewWithError creates and starts a scheduler facade and returns setup errors.

	// Example: construct with explicit error handling
	s, err := scheduler.NewWithError()
	if err != nil {
		return err
	}
	defer s.Stop()
	return nil
}

// main reports setup failures after run has finished cleanup.
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
