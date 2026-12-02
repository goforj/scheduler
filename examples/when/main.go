package main

import "github.com/goforj/scheduler/v2"

func main() {
	// When registers the job only if the condition returns true at registration.

	// Example: guard scheduling with a flag
	flag := true
	scheduler.New().When(func() bool { return flag }).Daily()
}
