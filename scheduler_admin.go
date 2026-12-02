package scheduler

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/google/uuid"
)

var ErrInvalidScheduleID = errors.New("invalid schedule id")

// Admin exposes schedule inspection and control operations for operator surfaces.
type Admin struct {
	s *Scheduler
}

// ScheduleInfo describes a scheduled job for UI and admin surfaces.
type ScheduleInfo struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Type       string   `json:"type"`
	Schedule   string   `json:"schedule"`
	Handler    string   `json:"handler"`
	HandlerRaw string   `json:"handler_raw"`
	Next       string   `json:"next"`
	NextRun    string   `json:"next_run"`
	Tags       []string `json:"tags"`
	Paused     bool     `json:"paused"`
}

// Admin returns a facade for scheduler inspection and control operations.
// @group Metadata
// Example: get the schedule controls
//
//	schedule := scheduler.New()
//	defer schedule.Stop()
//	admin := schedule.Admin()
//	fmt.Println(admin.IsPausedAll())
//	// Output: false
func (s *Scheduler) Admin() *Admin {
	return &Admin{s: s}
}

// ListSchedules returns a stable UI-friendly snapshot of the configured schedules.
// @group Metadata
// Example: list schedules for an operations view
//
//	schedule := scheduler.New()
//	defer schedule.Stop()
//	job := schedule.EveryMinute().Name("reports:generate").Do(func(context.Context) error { return nil })
//	if err := job.Error(); err != nil {
//		fmt.Println(err)
//		return
//	}
//	for _, info := range schedule.Admin().ListSchedules() {
//		fmt.Println(info.Name)
//		// Output: reports:generate
//	}
func (a *Admin) ListSchedules() []ScheduleInfo {
	jobInfos := a.s.JobsInfo()
	nextRunByID := map[uuid.UUID]time.Time{}
	for _, job := range a.s.Jobs() {
		next, err := job.NextRun()
		if err != nil {
			continue
		}
		nextRunByID[job.ID()] = next
	}

	now := time.Now()
	out := make([]ScheduleInfo, 0, len(jobInfos))
	for _, info := range jobInfos {
		nextRun := nextRunByID[info.ID]
		jobType := normalizeScheduleType(info.TargetKind)
		handler := strings.TrimSpace(info.Handler)
		if jobType == "" {
			if strings.Contains(info.Name, ":") {
				jobType = "command"
			} else {
				jobType = "function"
			}
		}
		schedule := strings.TrimSpace(info.Schedule)
		if schedule == "" {
			schedule = "-"
		}
		if handler == "" {
			if jobType == "command" {
				handler = strings.TrimSpace(info.Command)
				if handler == "" {
					handler = "-"
				}
			} else {
				handler = info.Name
			}
		}
		name := strings.TrimSpace(info.Name)
		if name == "" {
			name = strings.TrimSpace(info.Command)
		}
		if name == "" {
			name = "-"
		}
		rawHandler := handler
		out = append(out, ScheduleInfo{
			ID:         info.ID.String(),
			Name:       formatScheduleDisplayName(name),
			Type:       jobType,
			Schedule:   schedule,
			Handler:    formatScheduleDisplayName(handler),
			HandlerRaw: rawHandler,
			Next:       formatRelativeTime(now, nextRun),
			NextRun:    nextRun.Format(time.RFC3339),
			Tags:       info.Tags,
			Paused:     info.Paused,
		})
	}
	return out
}

// PauseSchedule pauses a fluent schedule by ID. Native jobs return errors.ErrUnsupported.
// @group Metadata
// Example: pause one schedule
//
//	schedule := scheduler.New()
//	defer schedule.Stop()
//	job := schedule.EveryMinute().Name("reports:generate").Do(func(context.Context) error { return nil })
//	if err := job.Error(); err != nil {
//		fmt.Println(err)
//		return
//	}
//	if err := schedule.Admin().PauseSchedule(job.Job().ID().String()); err != nil {
//		fmt.Println(err)
//	}
func (a *Admin) PauseSchedule(id string) error {
	return a.setSchedulePause(id, true)
}

// ResumeSchedule resumes a fluent schedule by ID. Native jobs return errors.ErrUnsupported.
// @group Metadata
// Example: resume a paused schedule
//
//	schedule := scheduler.New()
//	defer schedule.Stop()
//	job := schedule.EveryMinute().Name("reports:generate").Do(func(context.Context) error { return nil })
//	if err := job.Error(); err != nil {
//		fmt.Println(err)
//		return
//	}
//	admin := schedule.Admin()
//	id := job.Job().ID().String()
//	if err := admin.PauseSchedule(id); err != nil {
//		fmt.Println(err)
//		return
//	}
//	if err := admin.ResumeSchedule(id); err != nil {
//		fmt.Println(err)
//	}
func (a *Admin) ResumeSchedule(id string) error {
	return a.setSchedulePause(id, false)
}

// setSchedulePause requires a job wrapped by Scheduler before updating its pause flag.
func (a *Admin) setSchedulePause(id string, paused bool) error {
	job, err := a.findSchedule(id)
	if err != nil {
		return err
	}
	if !a.s.state.setRegisteredPause(job.ID(), paused) {
		return fmt.Errorf("scheduler: pause control unavailable for job %s: %w", id, errors.ErrUnsupported)
	}
	return nil
}

// RestartSchedule queues one immediate run of the selected job. For Scheduler
// jobs, this run bypasses pauses and calendar filters without changing them.
// Global execution limits and job locks still apply. The request expires if
// the scheduler cannot admit it within one minute. Job events report job-level
// lock rejection, cancellation, and admission timeout. For scheduler-wide
// lock rejection, use gocron's AfterLockError listener.
// @group Metadata
// Example: run a job once now
//
//	schedule := scheduler.New()
//	defer schedule.Stop()
//	done := make(chan struct{})
//	job := schedule.EveryDuration(time.Hour).Name("reports:generate").Do(func(context.Context) error {
//		fmt.Println("report generated")
//		// Output: report generated
//		close(done)
//		return nil
//	})
//	if err := job.Error(); err != nil {
//		fmt.Println(err)
//		return
//	}
//	if err := schedule.Admin().RestartSchedule(job.Job().ID().String()); err != nil {
//		fmt.Println(err)
//		return
//	}
//	select {
//	case <-done:
//	case <-time.After(time.Second):
//		fmt.Println("manual run timed out")
//	}
func (a *Admin) RestartSchedule(id string) error {
	job, err := a.findSchedule(id)
	if err != nil {
		return err
	}
	if run := a.s.state.registeredRun(job.ID()); run != nil {
		return a.s.restart(job, run, manualRunAdmissionTimeout)
	}
	return job.RunNow()
}

// findSchedule resolves an admin operation against the current recurring jobs.
func (a *Admin) findSchedule(id string) (gocron.Job, error) {
	jobID, err := parseScheduleID(id)
	if err != nil {
		return nil, err
	}
	for _, job := range a.s.Jobs() {
		if job.ID() == jobID {
			return job, nil
		}
	}
	return nil, gocron.ErrJobNotFound
}

// IsPausedAll reports whether all schedules are currently paused.
// @group Metadata
func (a *Admin) IsPausedAll() bool {
	return a.s.IsPausedAll()
}

// PauseAll halts job execution without removing schedule definitions.
// @group Metadata
func (a *Admin) PauseAll() error {
	return a.s.PauseAll()
}

// ResumeAll restarts job execution for all schedules.
// @group Metadata
func (a *Admin) ResumeAll() error {
	return a.s.ResumeAll()
}

func parseScheduleID(id string) (uuid.UUID, error) {
	jobID, err := uuid.Parse(id)
	if err != nil {
		return uuid.UUID{}, ErrInvalidScheduleID
	}
	return jobID, nil
}

func normalizeScheduleType(value string) string {
	trimmed := strings.TrimSpace(strings.ToLower(value))
	if trimmed == "" {
		return "function"
	}
	return trimmed
}

func formatRelativeTime(now, next time.Time) string {
	if next.IsZero() {
		return "-"
	}
	if next.Before(now) {
		return "now"
	}
	return "in " + next.Sub(now).Round(time.Second).String()
}

func formatScheduleDisplayName(value string) string {
	if strings.TrimSpace(value) == "" {
		return "-"
	}
	if strings.Contains(value, ":") {
		return value
	}
	if idx := strings.LastIndex(value, "/"); idx >= 0 && idx < len(value)-1 {
		value = value[idx+1:]
	}
	value = strings.ReplaceAll(value, "(*", "")
	value = strings.ReplaceAll(value, ").", ".")
	return value
}
