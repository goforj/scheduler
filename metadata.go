package scheduler

import (
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"

	"github.com/go-co-op/gocron/v2"
	"github.com/google/uuid"
)

var (
	anonymousFunctionPattern = regexp.MustCompile(`\.func\d+`)
	majorVersionPathPattern  = regexp.MustCompile(`/v\d+\.`)
)

// JobMetadata captures stored job details keyed by job ID.
type JobMetadata struct {
	ID           uuid.UUID
	Name         string
	Schedule     string
	ScheduleType string
	TargetKind   string
	Handler      string
	Command      string
	Tags         []string
	Paused       bool
}

// JobMetadata returns a detached copy of tracked metadata for registered jobs.
// @group Metadata
//
// Example: inspect scheduled jobs
//
//	b := scheduler.New().EverySecond().Do(func(context.Context) error { return nil })
//	for id, meta := range b.JobMetadata() {
//		_ = id
//		_ = meta.Name
//	}
func (j *JobBuilder) JobMetadata() map[uuid.UUID]JobMetadata {
	if j.state == nil {
		return map[uuid.UUID]JobMetadata{}
	}
	metadata := j.state.metadataCopy()
	if j.scheduler == nil || len(metadata) == 0 {
		return metadata
	}
	active := make(map[uuid.UUID]struct{})
	for _, job := range j.scheduler.Jobs() {
		active[job.ID()] = struct{}{}
	}
	for id := range metadata {
		if _, found := active[id]; !found {
			delete(metadata, id)
			j.state.removeRun(id)
		}
	}
	return metadata
}

// JobsInfo returns a stable, sorted snapshot of all known job metadata.
// This is a facade-friendly list form of JobMetadata including paused state.
// @group Metadata
//
// Example: iterate jobs for UI rendering
//
//	s := scheduler.New()
//	s.EverySecond().Name("heartbeat").Do(func(context.Context) error { return nil })
//	for _, job := range s.JobsInfo() {
//		_ = job.ID
//		_ = job.Name
//		_ = job.Paused
//	}
func (j *JobBuilder) JobsInfo() []JobMetadata {
	metadata := j.JobMetadata()
	out := make([]JobMetadata, 0, len(metadata))
	for _, job := range metadata {
		out = append(out, job)
	}
	return sortedMetadata(out)
}

// recordJob captures metadata for a registered native job.
func (j *JobBuilder) recordJob(job gocron.Job, task any) {
	if j.state == nil {
		j.state = newRuntimeState()
	}

	j.state.setMetadata(j.jobMetadata(job.ID(), job.Name(), job.Tags(), task))
}

// jobMetadata takes a diagnostic snapshot of the registration options.
func (j *JobBuilder) jobMetadata(id uuid.UUID, name string, tags []string, task any) JobMetadata {
	scheduleType, schedule := j.describeSchedule()
	kind := j.targetKind
	if kind == "" {
		kind = jobTargetFunction
	}

	meta := JobMetadata{
		ID:           id,
		Name:         name,
		Schedule:     schedule,
		ScheduleType: string(scheduleType),
		TargetKind:   string(kind),
		Tags:         tags,
	}

	if kind == jobTargetCommand || kind == jobTargetExec {
		meta.Command = buildCommandString(j.name, j.commandArgs)
		if meta.Name == "" {
			meta.Name = j.name
		}
	} else {
		meta.Handler = friendlyFuncName(task)
		if meta.Name == "" && j.name != "" {
			meta.Name = j.name
		}
	}

	return meta
}

// describeSchedule resolves the same expression used for execution and diagnostics.
func (j *JobBuilder) describeSchedule() (jobScheduleKind, string) {
	switch {
	case j.cronExpr != "":
		if j.timezone != "" && !strings.HasPrefix(j.cronExpr, "CRON_TZ=") && !strings.HasPrefix(j.cronExpr, "TZ=") {
			return jobScheduleCron, fmt.Sprintf("CRON_TZ=%s %s", j.timezone, j.cronExpr)
		}
		return jobScheduleCron, j.cronExpr
	case j.duration != nil:
		return jobScheduleInterval, j.duration.String()
	default:
		return jobScheduleUnknown, ""
	}
}

// buildCommandString renders the executable and arguments for diagnostics.
func buildCommandString(name string, args []string) string {
	if name == "" {
		return ""
	}
	if len(args) == 0 {
		return name
	}
	return strings.TrimSpace(name + " " + strings.Join(args, " "))
}

// friendlyFuncName trims the runtime symbol to a readable handler name.
func friendlyFuncName(fn any) string {
	if fn == nil {
		return ""
	}

	ptr := reflect.ValueOf(fn).Pointer()
	rf := runtime.FuncForPC(ptr)
	if rf == nil {
		return ""
	}

	name := rf.Name()
	name = strings.TrimSuffix(name, "-fm")

	anon := false
	funcRe := anonymousFunctionPattern
	if funcRe.MatchString(name) {
		anon = true
	}
	name = funcRe.ReplaceAllString(name, "")

	name = filepath.ToSlash(name)
	majorPathRe := majorVersionPathPattern
	name = majorPathRe.ReplaceAllString(name, ".")
	if idx := strings.LastIndex(name, "/"); idx != -1 && idx+1 < len(name) {
		name = name[idx+1:]
	}

	name = strings.ReplaceAll(name, "(*", "")
	name = strings.ReplaceAll(name, ")", "")
	name = strings.ReplaceAll(name, "..", ".")
	name = strings.TrimPrefix(name, ".")

	segments := strings.Split(name, ".")
	if len(segments) >= 3 {
		n := len(segments)
		typePart := segments[n-2]
		method := segments[n-1]
		anonSuffix := ""
		if anon {
			anonSuffix = " (anon func)"
		}
		return strings.TrimSpace(fmt.Sprintf("%s.%s%s", typePart, method, anonSuffix))
	}
	if len(segments) == 2 {
		out := strings.Join(segments, ".")
		if anon {
			return out + " (anon func)"
		}
		return out
	}
	if len(segments) == 1 {
		out := segments[0]
		if anon {
			return out + " (anon func)"
		}
		return out
	}
	return name
}
