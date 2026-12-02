package main

import (
	"fmt"
	"github.com/goforj/scheduler/v2"
)

func main() {
	// IsPausedAll reports whether global pause is enabled.

	// Example: inspect the global pause
	schedule := scheduler.New()
	defer schedule.Stop()
	if err := schedule.PauseAll(); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(schedule.IsPausedAll())
	// Output: true
}
