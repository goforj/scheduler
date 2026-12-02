package scheduler

import (
	"fmt"
	"time"
)

// Weekdays limits task execution to Monday through Friday. The job registers on any day.
// @group Filters
//
// Example: weekday-only execution
//
//	scheduler.New().Weekdays().DailyAt("09:00")
func (j *JobBuilder) Weekdays() *JobBuilder {
	j = j.forJob()
	j.runFilters = append(j.runFilters, func(now time.Time) bool { return isWeekday(now, now.Location()) })
	return j
}

// Weekends limits task execution to Saturday and Sunday. The job registers on any day.
// @group Filters
//
// Example: weekend-only execution
//
//	scheduler.New().Weekends().DailyAt("10:00")
func (j *JobBuilder) Weekends() *JobBuilder {
	j = j.forJob()
	j.runFilters = append(j.runFilters, func(now time.Time) bool { return isWeekend(now, now.Location()) })
	return j
}

// Sundays limits the job to Sundays.
// @group Filters
//
// Example: run only on Sundays
//
//	scheduler.New().Sundays().DailyAt("09:00")
func (j *JobBuilder) Sundays() *JobBuilder { return j.days(time.Sunday) }

// Mondays limits the job to Mondays.
// @group Filters
//
// Example: run only on Mondays
//
//	scheduler.New().Mondays().DailyAt("09:00")
func (j *JobBuilder) Mondays() *JobBuilder { return j.days(time.Monday) }

// Tuesdays limits the job to Tuesdays.
// @group Filters
//
// Example: run only on Tuesdays
//
//	scheduler.New().Tuesdays().DailyAt("09:00")
func (j *JobBuilder) Tuesdays() *JobBuilder { return j.days(time.Tuesday) }

// Wednesdays limits the job to Wednesdays.
// @group Filters
//
// Example: run only on Wednesdays
//
//	scheduler.New().Wednesdays().DailyAt("09:00")
func (j *JobBuilder) Wednesdays() *JobBuilder { return j.days(time.Wednesday) }

// Thursdays limits the job to Thursdays.
// @group Filters
//
// Example: run only on Thursdays
//
//	scheduler.New().Thursdays().DailyAt("09:00")
func (j *JobBuilder) Thursdays() *JobBuilder { return j.days(time.Thursday) }

// Fridays limits the job to Fridays.
// @group Filters
//
// Example: run only on Fridays
//
//	scheduler.New().Fridays().DailyAt("09:00")
func (j *JobBuilder) Fridays() *JobBuilder { return j.days(time.Friday) }

// Saturdays limits the job to Saturdays.
// @group Filters
//
// Example: run only on Saturdays
//
//	scheduler.New().Saturdays().DailyAt("09:00")
func (j *JobBuilder) Saturdays() *JobBuilder { return j.days(time.Saturday) }

// Days limits the job to a specific set of weekdays from Sunday through Saturday.
// @group Filters
//
// Example: pick custom weekdays
//
//	scheduler.New().Days(time.Monday, time.Wednesday, time.Friday).DailyAt("07:00")
func (j *JobBuilder) Days(days ...time.Weekday) *JobBuilder {
	j = j.forJob()
	set := make(map[time.Weekday]struct{}, len(days))
	for _, d := range days {
		if d < time.Sunday || d > time.Saturday {
			j.err = fmt.Errorf("scheduler: invalid weekday %d", d)
			return j
		}
		set[d] = struct{}{}
	}
	j.runFilters = append(j.runFilters, func(now time.Time) bool {
		_, ok := set[now.Weekday()]
		return ok
	})
	return j
}

func (j *JobBuilder) days(day time.Weekday) *JobBuilder {
	return j.Days(day)
}

// Between limits the job to run between the provided HH:MM times (inclusive).
// @group Filters
//
// Example: allow execution during business hours
//
//	scheduler.New().Between("09:00", "17:00").EveryMinute()
func (j *JobBuilder) Between(start, end string) *JobBuilder {
	j = j.forJob()
	startH, startM, err := parseHourMinute(start)
	if err != nil {
		j.err = fmt.Errorf("invalid Between start time: %w", err)
		return j
	}
	endH, endM, err := parseHourMinute(end)
	if err != nil {
		j.err = fmt.Errorf("invalid Between end time: %w", err)
		return j
	}
	j.runFilters = append(j.runFilters, func(now time.Time) bool {
		return timeInRange(now, startH, startM, endH, endM)
	})
	return j
}

// UnlessBetween prevents the job from running between the provided HH:MM times.
// @group Filters
//
// Example: pause execution overnight
//
//	scheduler.New().UnlessBetween("22:00", "06:00").EveryMinute()
func (j *JobBuilder) UnlessBetween(start, end string) *JobBuilder {
	j = j.forJob()
	startH, startM, err := parseHourMinute(start)
	if err != nil {
		j.err = fmt.Errorf("invalid UnlessBetween start time: %w", err)
		return j
	}
	endH, endM, err := parseHourMinute(end)
	if err != nil {
		j.err = fmt.Errorf("invalid UnlessBetween end time: %w", err)
		return j
	}
	j.runFilters = append(j.runFilters, func(now time.Time) bool {
		return !timeInRange(now, startH, startM, endH, endM)
	})
	return j
}

// isWeekday reports whether a local date falls from Monday through Friday.
func isWeekday(t time.Time, loc *time.Location) bool {
	w := t.In(loc).Weekday()
	return w >= time.Monday && w <= time.Friday
}

// isWeekend reports whether a local date falls on Saturday or Sunday.
func isWeekend(t time.Time, loc *time.Location) bool {
	w := t.In(loc).Weekday()
	return w == time.Saturday || w == time.Sunday
}

// timeInRange compares local clock minutes, including both endpoints.
func timeInRange(now time.Time, startH, startM, endH, endM int) bool {
	minute := now.Hour()*60 + now.Minute()
	start, end := startH*60+startM, endH*60+endM
	if end < start {
		return minute >= start || minute <= end
	}
	return minute >= start && minute <= end
}
