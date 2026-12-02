package main

import (
	"fmt"
	"github.com/goforj/scheduler/v2"
)

func main() {
	// Admin returns a facade for scheduler inspection and control operations.

	// Example: get the schedule controls
	schedule := scheduler.New()
	defer schedule.Stop()
	admin := schedule.Admin()
	fmt.Println(admin.IsPausedAll())
	// Output: false
}
