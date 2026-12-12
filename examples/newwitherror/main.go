package main

import (
	"fmt"
	"goforj.dev/scheduler/v2"
	"os"
)

func main() {
	// NewWithError creates and starts a scheduler facade and returns setup errors.

	// Example: construct with explicit error handling
	s, err := scheduler.NewWithError()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return
	}
	defer s.Stop()
}
