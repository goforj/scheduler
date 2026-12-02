package main

import "github.com/goforj/scheduler/v2"

func main() {
	// Skip suppresses registration if the condition returns true at registration.

	// Example: suppress jobs based on a switch
	enabled := false
	scheduler.New().Skip(func() bool { return !enabled }).Daily()
}
