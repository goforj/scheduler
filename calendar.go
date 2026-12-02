package scheduler

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-co-op/gocron/v2"
)

// EverySecond schedules the job to run every 1 second.
// @group Intervals
//
// Example: heartbeat job each second
//
//	scheduler.New().EverySecond().Do(func(context.Context) error { return nil })
func (j *JobBuilder) EverySecond() *JobBuilder {
	return j.every(1 * time.Second)
}

// EveryTwoSeconds schedules the job to run every 2 seconds.
// @group Intervals
//
// Example: throttle a task to two seconds
//
//	scheduler.New().EveryTwoSeconds().Do(func(context.Context) error { return nil })
func (j *JobBuilder) EveryTwoSeconds() *JobBuilder {
	return j.every(2 * time.Second)
}

// EveryFiveSeconds schedules the job to run every 5 seconds.
// @group Intervals
//
// Example: space out work every five seconds
//
//	scheduler.New().EveryFiveSeconds().Do(func(context.Context) error { return nil })
func (j *JobBuilder) EveryFiveSeconds() *JobBuilder {
	return j.every(5 * time.Second)
}

// EveryTenSeconds schedules the job to run every 10 seconds.
// @group Intervals
//
// Example: poll every ten seconds
//
//	scheduler.New().EveryTenSeconds().Do(func(context.Context) error { return nil })
func (j *JobBuilder) EveryTenSeconds() *JobBuilder {
	return j.every(10 * time.Second)
}

// EveryFifteenSeconds schedules the job to run every 15 seconds.
// @group Intervals
//
// Example: run at fifteen-second cadence
//
//	scheduler.New().EveryFifteenSeconds().Do(func(context.Context) error { return nil })
func (j *JobBuilder) EveryFifteenSeconds() *JobBuilder {
	return j.every(15 * time.Second)
}

// EveryTwentySeconds schedules the job to run every 20 seconds.
// @group Intervals
//
// Example: run once every twenty seconds
//
//	scheduler.New().EveryTwentySeconds().Do(func(context.Context) error { return nil })
func (j *JobBuilder) EveryTwentySeconds() *JobBuilder {
	return j.every(20 * time.Second)
}

// EveryThirtySeconds schedules the job to run every 30 seconds.
// @group Intervals
//
// Example: execute every thirty seconds
//
//	scheduler.New().EveryThirtySeconds().Do(func(context.Context) error { return nil })
func (j *JobBuilder) EveryThirtySeconds() *JobBuilder {
	return j.every(30 * time.Second)
}

// EveryMinute schedules the job to run every 1 minute.
// @group Intervals
//
// Example: run a task each minute
//
//	scheduler.New().EveryMinute().Do(func(context.Context) error { return nil })
func (j *JobBuilder) EveryMinute() *JobBuilder {
	return j.every(1 * time.Minute)
}

// EveryTwoMinutes schedules the job to run every 2 minutes.
// @group Intervals
//
// Example: job that runs every two minutes
//
//	scheduler.New().EveryTwoMinutes().Do(func(context.Context) error { return nil })
func (j *JobBuilder) EveryTwoMinutes() *JobBuilder {
	return j.every(2 * time.Minute)
}

// EveryThreeMinutes schedules the job to run every 3 minutes.
// @group Intervals
//
// Example: run every three minutes
//
//	scheduler.New().EveryThreeMinutes().Do(func(context.Context) error { return nil })
func (j *JobBuilder) EveryThreeMinutes() *JobBuilder {
	return j.every(3 * time.Minute)
}

// EveryFourMinutes schedules the job to run every 4 minutes.
// @group Intervals
//
// Example: run every four minutes
//
//	scheduler.New().EveryFourMinutes().Do(func(context.Context) error { return nil })
func (j *JobBuilder) EveryFourMinutes() *JobBuilder {
	return j.every(4 * time.Minute)
}

// EveryFiveMinutes schedules the job to run every 5 minutes.
// @group Intervals
//
// Example: run every five minutes
//
//	scheduler.New().EveryFiveMinutes().Do(func(context.Context) error { return nil })
func (j *JobBuilder) EveryFiveMinutes() *JobBuilder {
	return j.every(5 * time.Minute)
}

// EveryTenMinutes schedules the job to run every 10 minutes.
// @group Intervals
//
// Example: run every ten minutes
//
//	scheduler.New().EveryTenMinutes().Do(func(context.Context) error { return nil })
func (j *JobBuilder) EveryTenMinutes() *JobBuilder {
	return j.every(10 * time.Minute)
}

// EveryFifteenMinutes schedules the job to run every 15 minutes.
// @group Intervals
//
// Example: run every fifteen minutes
//
//	scheduler.New().EveryFifteenMinutes().Do(func(context.Context) error { return nil })
func (j *JobBuilder) EveryFifteenMinutes() *JobBuilder {
	return j.every(15 * time.Minute)
}

// EveryThirtyMinutes schedules the job to run every 30 minutes.
// @group Intervals
//
// Example: run every thirty minutes
//
//	scheduler.New().EveryThirtyMinutes().Do(func(context.Context) error { return nil })
func (j *JobBuilder) EveryThirtyMinutes() *JobBuilder {
	return j.every(30 * time.Minute)
}

// Hourly schedules the job to run every hour.
// @group Intervals
//
// Example: run something hourly
//
//	scheduler.New().Hourly().Do(func(context.Context) error { return nil })
func (j *JobBuilder) Hourly() *JobBuilder {
	return j.every(1 * time.Hour)
}

// HourlyAt schedules the job to run every hour at the specified minute.
// @group Intervals
//
// Example: run at the 5th minute of each hour
//
//	scheduler.New().HourlyAt(5)
func (j *JobBuilder) HourlyAt(minute int) *JobBuilder {
	return j.Cron(fmt.Sprintf("%d * * * *", minute))
}

// EveryOddHour schedules the job to run every odd-numbered hour at the specified minute.
// @group Intervals
//
// Example: run every odd hour
//
//	scheduler.New().EveryOddHour(10)
func (j *JobBuilder) EveryOddHour(minute int) *JobBuilder {
	return j.Cron(fmt.Sprintf("%d 1-23/2 * * *", minute))
}

// EveryTwoHours schedules the job to run every two hours at the specified minute.
// @group Intervals
//
// Example: run every two hours
//
//	scheduler.New().EveryTwoHours(15)
func (j *JobBuilder) EveryTwoHours(minute int) *JobBuilder {
	return j.Cron(fmt.Sprintf("%d */2 * * *", minute))
}

// EveryThreeHours schedules the job to run every three hours at the specified minute.
// @group Intervals
//
// Example: run every three hours
//
//	scheduler.New().EveryThreeHours(20)
func (j *JobBuilder) EveryThreeHours(minute int) *JobBuilder {
	return j.Cron(fmt.Sprintf("%d */3 * * *", minute))
}

// EveryFourHours schedules the job to run every four hours at the specified minute.
// @group Intervals
//
// Example: run every four hours
//
//	scheduler.New().EveryFourHours(25)
func (j *JobBuilder) EveryFourHours(minute int) *JobBuilder {
	return j.Cron(fmt.Sprintf("%d */4 * * *", minute))
}

// EverySixHours schedules the job to run every six hours at the specified minute.
// @group Intervals
//
// Example: run every six hours
//
//	scheduler.New().EverySixHours(30)
func (j *JobBuilder) EverySixHours(minute int) *JobBuilder {
	return j.Cron(fmt.Sprintf("%d */6 * * *", minute))
}

// Daily schedules the job to run once per day at midnight.
// @group Calendar
//
// Example: nightly task
//
//	scheduler.New().Daily()
func (j *JobBuilder) Daily() *JobBuilder {
	return j.Cron("0 0 * * *")
}

// DailyAt schedules the job to run daily at a specific time (e.g., "13:00").
// @group Calendar
//
// Example: run at lunch time daily
//
//	scheduler.New().DailyAt("12:30")
func (j *JobBuilder) DailyAt(hm string) *JobBuilder {
	j = j.forJob()
	hour, minute, err := parseHourMinute(hm)
	if err != nil {
		j.err = fmt.Errorf("invalid DailyAt format: %w", err)
		return j
	}
	return j.Cron(fmt.Sprintf("%d %d * * *", minute, hour))
}

// TwiceDaily schedules the job to run daily at two specified hours (e.g., 1 and 13).
// @group Calendar
//
// Example: run two times per day
//
//	scheduler.New().TwiceDaily(1, 13)
func (j *JobBuilder) TwiceDaily(h1, h2 int) *JobBuilder {
	return j.Cron(fmt.Sprintf("0 %d,%d * * *", h1, h2))
}

// TwiceDailyAt schedules the job to run daily at two specified times (e.g., 1:15 and 13:15).
// @group Calendar
//
// Example: run twice daily at explicit minutes
//
//	scheduler.New().TwiceDailyAt(1, 13, 15)
func (j *JobBuilder) TwiceDailyAt(h1, h2, m int) *JobBuilder {
	return j.Cron(fmt.Sprintf("%d %d,%d * * *", m, h1, h2))
}

// Weekly schedules the job to run once per week on Sunday at midnight.
// @group Calendar
//
// Example: weekly maintenance
//
//	scheduler.New().Weekly()
func (j *JobBuilder) Weekly() *JobBuilder {
	return j.Cron("0 0 * * 0")
}

// WeeklyOn schedules the job to run weekly on a specific day of the week and time.
// Day uses 0 = Sunday through 6 = Saturday.
// @group Calendar
//
// Example: run each Monday at 08:00
//
//	scheduler.New().WeeklyOn(1, "8:00")
func (j *JobBuilder) WeeklyOn(day int, hm string) *JobBuilder {
	j = j.forJob()
	hour, minute, err := parseHourMinute(hm)
	if err != nil {
		j.err = fmt.Errorf("invalid WeeklyOn time format: %w", err)
		return j
	}

	return j.Cron(fmt.Sprintf("%d %d * * %d", minute, hour, day))
}

// Monthly schedules the job to run on the first day of each month at midnight.
// @group Calendar
//
// Example: first-of-month billing
//
//	scheduler.New().Monthly()
func (j *JobBuilder) Monthly() *JobBuilder {
	return j.Cron("0 0 1 * *")
}

// MonthlyOn schedules the job to run on a specific day of the month at a given time.
// @group Calendar
//
// Example: run on the 15th of each month
//
//	scheduler.New().MonthlyOn(15, "09:30")
func (j *JobBuilder) MonthlyOn(day int, hm string) *JobBuilder {
	j = j.forJob()
	hour, minute, err := parseHourMinute(hm)
	if err != nil {
		j.err = fmt.Errorf("invalid MonthlyOn time format: %w", err)
		return j
	}
	return j.Cron(fmt.Sprintf("%d %d %d * *", minute, hour, day))
}

// TwiceMonthly schedules the job to run on two specific days of the month at the given time.
// @group Calendar
//
// Example: run on two days each month
//
//	scheduler.New().TwiceMonthly(1, 15, "10:00")
func (j *JobBuilder) TwiceMonthly(d1, d2 int, hm string) *JobBuilder {
	j = j.forJob()
	hour, minute, err := parseHourMinute(hm)
	if err != nil {
		j.err = fmt.Errorf("invalid TwiceMonthly time format: %w", err)
		return j
	}
	return j.Cron(fmt.Sprintf("%d %d %d,%d * *", minute, hour, d1, d2))
}

// LastDayOfMonth schedules the job to run on the last day of each month at a specific time.
// @group Calendar
//
// Example: run on the last day of the month
//
//	scheduler.New().LastDayOfMonth("23:30")
func (j *JobBuilder) LastDayOfMonth(hm string) *JobBuilder {
	j = j.forJob()
	hour, minute, err := parseHourMinute(hm)
	if err != nil {
		j.err = fmt.Errorf("invalid LastDayOfMonth time format: %w", err)
		return j
	}
	return j.Cron(fmt.Sprintf("%d %d L * *", minute, hour))
}

// Quarterly schedules the job to run on the first day of each quarter at midnight.
// @group Calendar
//
// Example: quarterly trigger
//
//	scheduler.New().Quarterly()
func (j *JobBuilder) Quarterly() *JobBuilder {
	return j.Cron("0 0 1 1,4,7,10 *")
}

// QuarterlyOn schedules the job to run on a specific day of each quarter at a given time.
// @group Calendar
//
// Example: quarterly on a specific day
//
//	scheduler.New().QuarterlyOn(3, "12:00")
func (j *JobBuilder) QuarterlyOn(day int, hm string) *JobBuilder {
	j = j.forJob()
	hour, minute, err := parseHourMinute(hm)
	if err != nil {
		j.err = fmt.Errorf("invalid QuarterlyOn time format: %w", err)
		return j
	}
	return j.Cron(fmt.Sprintf("%d %d %d 1,4,7,10 *", minute, hour, day))
}

// Yearly schedules the job to run on January 1st every year at midnight.
// @group Calendar
//
// Example: yearly trigger
//
//	scheduler.New().Yearly()
func (j *JobBuilder) Yearly() *JobBuilder {
	return j.Cron("0 0 1 1 *")
}

// YearlyOn schedules the job to run every year on a specific month, day, and time.
// @group Calendar
//
// Example: yearly on a specific date
//
//	scheduler.New().YearlyOn(12, 25, "06:45")
func (j *JobBuilder) YearlyOn(month, day int, hm string) *JobBuilder {
	j = j.forJob()
	hour, minute, err := parseHourMinute(hm)
	if err != nil {
		j.err = fmt.Errorf("invalid YearlyOn time format: %w", err)
		return j
	}
	return j.Cron(fmt.Sprintf("%d %d %d %d *", minute, hour, day, month))
}

// monthEndCron uses ordinary cron candidates and admits only the month's final day.
type monthEndCron struct {
	cron       gocron.Cron
	expression string
	zone       string
	location   *time.Location
}

// newMonthEndCron recognizes the last-day expression emitted by LastDayOfMonth.
func newMonthEndCron(expression string) *monthEndCron {
	if !strings.HasSuffix(expression, " L * *") {
		return nil
	}
	fields := strings.Fields(expression)
	zone := ""
	if option, value, found := strings.Cut(fields[0], "="); found && (option == "TZ" || option == "CRON_TZ") {
		zone = value
		fields = fields[1:]
	}
	if len(fields) != 5 && len(fields) != 6 {
		return nil
	}
	// Every month has at least 28 days. Let the cron engine handle local time transitions.
	fields[len(fields)-3] = "28-31"
	return &monthEndCron{
		cron:       gocron.NewDefaultCron(true),
		expression: strings.Join(fields, " "),
		zone:       zone,
	}
}

// IsValid validates the candidate schedule in the same timezone as the original expression.
func (c *monthEndCron) IsValid(_ string, location *time.Location, now time.Time) error {
	if c.zone != "" {
		configured, err := time.LoadLocation(c.zone)
		if err != nil {
			return errors.Join(gocron.ErrCronJobParse, err)
		}
		location = configured
	}
	c.location = location
	return c.cron.IsValid(c.expression, location, now)
}

// Next returns the first candidate whose local date is the end of its month.
func (c *monthEndCron) Next(after time.Time) time.Time {
	next := c.cron.Next(after)
	for !next.IsZero() {
		year, month, day := next.In(c.location).Date()
		if day == time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day() {
			return next
		}
		next = c.cron.Next(next)
	}
	return next
}
