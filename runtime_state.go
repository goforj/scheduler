package scheduler

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/google/uuid"
)

type JobEventType string

const (
	JobStarted   JobEventType = "job_started"
	JobSucceeded JobEventType = "job_succeeded"
	JobFailed    JobEventType = "job_failed"
	JobSkipped   JobEventType = "job_skipped"
)

type JobSkipReason string

const (
	JobSkipPaused JobSkipReason = "paused"
	// JobSkipCalendar reports a run suppressed by its day or time window.
	JobSkipCalendar JobSkipReason = "calendar"
	// JobSkipOverlap reports a run suppressed because the job is already executing.
	JobSkipOverlap JobSkipReason = "overlap"
	// JobSkipCanceled reports a job whose context was canceled before its task started.
	JobSkipCanceled JobSkipReason = "canceled"
	// JobSkipLock reports a run rejected by its assigned job-level locker.
	JobSkipLock JobSkipReason = "lock"
	// JobSkipAdmission reports a manual run that the scheduler did not admit in time.
	JobSkipAdmission JobSkipReason = "admission_timeout"
	// JobSkipCondition reports a run rejected by a runtime condition.
	JobSkipCondition JobSkipReason = "condition"
	// JobSkipOccurrence reports a duplicate occurrence or a failed occurrence claim.
	JobSkipOccurrence JobSkipReason = "occurrence"
)

type JobEvent struct {
	Type       JobEventType
	JobID      uuid.UUID
	Name       string
	TargetKind string
	Attempt    int
	Duration   time.Duration
	Error      error
	Reason     string
	OccurredAt time.Time
}

type JobObserver interface {
	OnJobEvent(ctx context.Context, event JobEvent)
}

type JobObserverFunc func(ctx context.Context, event JobEvent)

func (f JobObserverFunc) OnJobEvent(ctx context.Context, event JobEvent) { f(ctx, event) }

type runtimeState struct {
	mu            sync.RWMutex
	lifecycle     context.Context
	stop          context.CancelFunc
	pausedAll     bool
	pauseStore    PauseStore
	pausedJobs    map[uuid.UUID]bool
	metadata      map[uuid.UUID]JobMetadata
	observers     []JobObserver
	runs          map[uuid.UUID]*scheduledRun
	decorator     func(context.Context) context.Context
	commandRunner CommandRunner
	now           func() time.Time
}

func newRuntimeState() *runtimeState {
	lifecycle, stop := context.WithCancel(context.Background())
	return &runtimeState{
		lifecycle:     lifecycle,
		commandRunner: execCommandRunner{},
		now:           nowFunc,
		stop:          stop,
		pausedJobs:    make(map[uuid.UUID]bool),
		metadata:      make(map[uuid.UUID]JobMetadata),
		runs:          make(map[uuid.UUID]*scheduledRun),
	}
}

// jobDefaults snapshots scheduler-wide command and clock settings for a new builder.
func (s *runtimeState) jobDefaults() (CommandRunner, func() time.Time) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.commandRunner, s.now
}

// setCommandRunner sets the runner used by future builders.
func (s *runtimeState) setCommandRunner(runner CommandRunner) {
	s.mu.Lock()
	s.commandRunner = runner
	s.mu.Unlock()
}

// setNowFunc sets the clock used by future builders.
func (s *runtimeState) setNowFunc(now func() time.Time) {
	s.mu.Lock()
	s.now = now
	s.mu.Unlock()
}

// setPauseStore installs the optional shared flag backend.
func (s *runtimeState) setPauseStore(store PauseStore) {
	s.mu.Lock()
	s.pauseStore = store
	s.mu.Unlock()
}

// setGlobalPause writes to the shared flag or updates local state.
func (s *runtimeState) setGlobalPause(paused bool) error {
	s.mu.Lock()
	store := s.pauseStore
	if store == nil {
		s.pausedAll = paused
	}
	s.mu.Unlock()
	if store != nil {
		return store.SetPaused(s.lifecycle, paused)
	}
	return nil
}

// globalPause reads local state or the configured shared flag.
func (s *runtimeState) globalPause(ctx context.Context) (bool, error) {
	s.mu.RLock()
	store, paused := s.pauseStore, s.pausedAll
	s.mu.RUnlock()
	if store != nil {
		return store.Paused(ctx)
	}
	return paused, nil
}

// isPausedAll reports unavailable shared pause state as paused.
func (s *runtimeState) isPausedAll() bool {
	paused, err := s.globalPause(s.lifecycle)
	return paused || err != nil
}

func (s *runtimeState) pauseJob(id uuid.UUID) {
	s.mu.Lock()
	s.pausedJobs[id] = true
	s.mu.Unlock()
}

func (s *runtimeState) resumeJob(id uuid.UUID) {
	s.mu.Lock()
	delete(s.pausedJobs, id)
	s.mu.Unlock()
}

// setRegisteredPause keeps native jobs and concurrently removed jobs out of the pause map.
func (s *runtimeState) setRegisteredPause(id uuid.UUID, paused bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.runs[id] == nil {
		return false
	}
	if paused {
		s.pausedJobs[id] = true
	} else {
		delete(s.pausedJobs, id)
	}
	return true
}

func (s *runtimeState) isJobPaused(id uuid.UUID) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pausedJobs[id]
}

// executionPause checks the local controls together before reading the optional shared flag.
func (s *runtimeState) executionPause(ctx context.Context, id uuid.UUID) (bool, error) {
	s.mu.RLock()
	store, jobPaused, allPaused := s.pauseStore, s.pausedJobs[id], s.pausedAll
	s.mu.RUnlock()

	if jobPaused || store == nil {
		return jobPaused || allPaused, nil
	}
	return store.Paused(ctx)
}

// setMetadata publishes diagnostics only if native interop has kept the original run.
func (s *runtimeState) setMetadata(run *scheduledRun, meta JobMetadata) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.runs[run.id] == run {
		meta.Tags = slices.Clone(meta.Tags)
		s.metadata[meta.ID] = meta
	}
}

func (s *runtimeState) metadataCopy() map[uuid.UUID]JobMetadata {
	paused := s.isPausedAll()
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[uuid.UUID]JobMetadata, len(s.metadata))
	for id, meta := range s.metadata {
		meta.Paused = paused || s.pausedJobs[id]
		meta.Tags = slices.Clone(meta.Tags)
		out[id] = meta
	}
	return out
}

// sortedMetadata orders diagnostic snapshots without holding the runtime lock.
func sortedMetadata(out []JobMetadata) []JobMetadata {
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name == out[j].Name {
			return out[i].ID.String() < out[j].ID.String()
		}
		return out[i].Name < out[j].Name
	})

	return out
}

func (s *runtimeState) addObserver(observer JobObserver) {
	if observer == nil {
		return
	}
	s.mu.Lock()
	s.observers = append(s.observers, observer)
	s.mu.Unlock()
}

func (s *runtimeState) emit(ctx context.Context, event JobEvent) {
	s.mu.RLock()
	observers := append([]JobObserver(nil), s.observers...)
	s.mu.RUnlock()

	for _, observer := range observers {
		observer.OnJobEvent(ctx, event)
	}
}

// register rejects native acknowledgments when shutdown prevents registration.
func (s *runtimeState) register(scheduler SchedulerAdapter, definition gocron.JobDefinition, task gocron.Task, options ...gocron.JobOption) (gocron.Job, error) {
	return s.checkRegistration(func() (gocron.Job, error) {
		return scheduler.NewJob(definition, task, options...)
	})
}

// checkRegistration verifies a native addition or replacement against the facade lifecycle.
func (s *runtimeState) checkRegistration(register func() (gocron.Job, error)) (gocron.Job, error) {
	if err := s.lifecycle.Err(); err != nil {
		return nil, err
	}
	job, err := register()
	if err != nil {
		return nil, err
	}
	if err := s.lifecycle.Err(); err != nil {
		return nil, err
	}
	if job == nil {
		return nil, fmt.Errorf("scheduler: native registration returned no job")
	}
	return job, nil
}

// setRun records the execution policy used for a job and its manual runs.
func (s *runtimeState) setRun(run *scheduledRun) {
	s.mu.Lock()
	s.runs[run.id] = run
	s.mu.Unlock()
}

// registeredRun looks up the execution policy behind a native job.
func (s *runtimeState) registeredRun(id uuid.UUID) *scheduledRun {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.runs[id]
}

// removeRun clears state for a job that failed to register or was removed.
func (s *runtimeState) removeRun(id uuid.UUID) {
	s.mu.Lock()
	delete(s.runs, id)
	delete(s.metadata, id)
	delete(s.pausedJobs, id)
	s.mu.Unlock()
}

// setDecorator changes the context decorator used for subsequent invocations.
func (s *runtimeState) setDecorator(decorator func(context.Context) context.Context) {
	s.mu.Lock()
	s.decorator = decorator
	s.mu.Unlock()
}

// contextDecorator reads the configured decorator without holding the lock while it runs.
func (s *runtimeState) contextDecorator() func(context.Context) context.Context {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.decorator
}
