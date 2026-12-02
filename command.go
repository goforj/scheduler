package scheduler

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// Command executes the current binary with the given subcommand and variadic args.
// Use Exec for arbitrary executables. The job context and a ten-minute timeout bound the run.
// @group Commands
//
// Example: run a CLI subcommand on schedule
//
//	scheduler.New().Cron("0 0 * * *").Command("jobs:purge", "--force")
func (j *JobBuilder) Command(subcommand string, args ...string) *JobBuilder {
	j = j.forJob()
	return j.scheduleExecTarget(subcommand, args, true, jobTargetCommand)
}

// Exec runs an external executable with variadic args.
// The job context and a ten-minute timeout bound the run.
// @group Commands
//
// Example: run a system executable on schedule
//
//	scheduler.New().Cron("0 0 * * *").Exec("/usr/bin/env", "echo", "hello")
func (j *JobBuilder) Exec(executable string, args ...string) *JobBuilder {
	j = j.forJob()
	return j.scheduleExecTarget(executable, args, false, jobTargetExec)
}

// scheduleExecTarget captures the executable, runner, and owned arguments.
func (j *JobBuilder) scheduleExecTarget(commandOrExecutable string, args []string, selfBinary bool, kind jobTargetKind) *JobBuilder {
	if strings.TrimSpace(commandOrExecutable) == "" {
		j.lastJob = nil
		j.err = fmt.Errorf("scheduler: a command or executable is required")
		return j
	}
	j.commandTarget = commandOrExecutable
	j.targetKind = kind
	args = slices.Clone(args)
	j.commandArgs = args
	j.extraTags = nil

	// turn CLI args into tags
	if len(args) > 0 {
		// collapse into one quoted string
		joined := strings.Join(args, " ")
		j.extraTags = []string{fmt.Sprintf("args=\"%s\"", joined)}
	}

	return j.doWithRunner(commandTask(j.commandRunner, os.Executable, commandOrExecutable, args, selfBinary))
}

// commandTask resolves the current executable inside the job so lookup failures reach its hooks.
func commandTask(runner CommandRunner, executable func() (string, error), target string, args []string, selfBinary bool) func(context.Context) error {
	return func(ctx context.Context) error {
		exe := target
		if selfBinary {
			self, err := executable()
			if err != nil {
				return fmt.Errorf("unable to determine executable path: %w", err)
			}
			exe = self
		}

		ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()

		if selfBinary {
			return runner.Run(ctx, exe, append([]string{target}, args...))
		}
		return runner.Run(ctx, exe, slices.Clone(args))
	}
}

// CommandRunner abstracts exec so callers/tests can override.
type CommandRunner interface {
	Run(ctx context.Context, exe string, args []string) error
}

// CommandRunnerFunc adapts a function to satisfy CommandRunner.
// @group Adapters
//
// Example: wrap a function as a runner
//
//	runner := scheduler.CommandRunnerFunc(func(ctx context.Context, exe string, args []string) error {
//		return nil
//	})
//	_ = runner.Run(context.Background(), "/bin/true", []string{})
type CommandRunnerFunc func(ctx context.Context, exe string, args []string) error

// Run executes the underlying function.
// @group Adapters
//
// Example: execute the wrapped function
//
//	runner := scheduler.CommandRunnerFunc(func(ctx context.Context, exe string, args []string) error {
//		return nil
//	})
//	_ = runner.Run(context.Background(), "echo", []string{"hi"})
func (f CommandRunnerFunc) Run(ctx context.Context, exe string, args []string) error {
	return f(ctx, exe, args)
}

type execCommandRunner struct{}

// Run executes a command with the invocation context and process output streams.
func (execCommandRunner) Run(ctx context.Context, exe string, args []string) error {
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
