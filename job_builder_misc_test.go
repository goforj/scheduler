package scheduler

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jonboulle/clockwork"
	"github.com/stretchr/testify/require"
)

func TestWithNowFuncAndName(t *testing.T) {
	clock := clockwork.NewFakeClock()
	s := newTestScheduler(clock)
	defer s.Shutdown()

	fixed := time.Date(2025, time.January, 1, 10, 0, 0, 0, time.UTC)
	jb := newJobBuilder(s).WithNowFunc(func() time.Time { return fixed }).Name("custom")
	jb.EveryMinute().Do(func(context.Context) error { return nil })

	run := jb.state.registeredRun(jb.Job().ID())
	require.NotNil(t, run)
	require.Equal(t, fixed, run.now())
	require.Equal(t, "custom", jb.Job().Name())
}

func TestRunInBackgroundCommand(t *testing.T) {
	clock := clockwork.NewFakeClock()
	s := newTestScheduler(clock)
	defer s.Shutdown()

	done := make(chan struct{})
	runner := &stubRunner{done: done}

	jb := newJobBuilder(s).
		RunInBackground().
		WithCommandRunner(runner).
		Cron("0 * * * *").
		Command("demo:task")

	require.NotNil(t, jb.Job())
	require.NoError(t, jb.Job().RunNow())

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("background command did not complete")
	}
}

func TestExecCommandRunner(t *testing.T) {
	tmpDir := t.TempDir()
	script := filepath.Join(tmpDir, "echo.sh")
	err := os.WriteFile(script, []byte("#!/bin/sh\necho hello"), 0o755)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	err = (execCommandRunner{}).Run(ctx, script, nil)
	require.NoError(t, err)
}

// TestCommandExecutableLookupFailure reports resolution failures before starting a process.
func TestCommandExecutableLookupFailure(t *testing.T) {
	expected := errors.New("self executable unavailable")
	task := commandTask(CommandRunnerFunc(func(context.Context, string, []string) error {
		t.Fatal("runner was called after executable lookup failed")
		return nil
	}), func() (string, error) {
		return "", expected
	}, "reports:run", nil, true)
	err := task(context.Background())
	require.ErrorIs(t, err, expected)
	require.ErrorContains(t, err, "determine executable path")
}

// TestEmptyCommandTargetsFailRegistration verifies invalid targets never reach the command runner.
func TestEmptyCommandTargetsFailRegistration(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	command := s.EveryMinute().Command("")
	require.ErrorContains(t, command.Error(), "command or executable is required")
	require.Nil(t, command.Job())
	executable := s.EveryMinute().Exec(" \t")
	require.ErrorContains(t, executable.Error(), "command or executable is required")
	require.Nil(t, executable.Job())
	require.Empty(t, s.Jobs())
}
