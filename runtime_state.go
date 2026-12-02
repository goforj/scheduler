package scheduler

import (
	"context"
	"slices"
	"sort"
	"sync"
	"time"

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
	mu         sync.RWMutex
	pausedAll  bool
	pausedJobs map[uuid.UUID]bool
	metadata   map[uuid.UUID]JobMetadata
	attempts   map[uuid.UUID]int
	observers  []JobObserver
	runs       map[uuid.UUID]*scheduledRun
	decorator  func(context.Context) context.Context
}

func newRuntimeState() *runtimeState {
	return &runtimeState{
		pausedJobs: make(map[uuid.UUID]bool),
		metadata:   make(map[uuid.UUID]JobMetadata),
		attempts:   make(map[uuid.UUID]int),
		runs:       make(map[uuid.UUID]*scheduledRun),
	}
}

func (s *runtimeState) pauseAll() {
	s.mu.Lock()
	s.pausedAll = true
	s.mu.Unlock()
}

func (s *runtimeState) resumeAll() {
	s.mu.Lock()
	s.pausedAll = false
	s.mu.Unlock()
}

func (s *runtimeState) isPausedAll() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pausedAll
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

func (s *runtimeState) isJobPaused(id uuid.UUID) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pausedJobs[id]
}

func (s *runtimeState) isExecutionPaused(id uuid.UUID) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pausedAll || s.pausedJobs[id]
}

func (s *runtimeState) setMetadata(meta JobMetadata) {
	s.mu.Lock()
	meta.Tags = slices.Clone(meta.Tags)
	s.metadata[meta.ID] = meta
	s.mu.Unlock()
}

func (s *runtimeState) metadataCopy() map[uuid.UUID]JobMetadata {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[uuid.UUID]JobMetadata, len(s.metadata))
	for id, meta := range s.metadata {
		meta.Paused = s.pausedAll || s.pausedJobs[id]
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

func (s *runtimeState) nextAttempt(id uuid.UUID) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.attempts[id]++
	return s.attempts[id]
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
	delete(s.attempts, id)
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
