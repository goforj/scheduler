package scheduler

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/jonboulle/clockwork"
	"github.com/stretchr/testify/require"
)

// TestMonthEndSchedules verifies next runs, including February and local dates across DST.
func TestMonthEndSchedules(t *testing.T) {
	for _, tc := range []struct {
		name, zone string
		year, feb  int
		explicit   bool
	}{
		{"scheduler timezone and non-leap year", "UTC", 2027, 28, false},
		{"job timezone and leap year", "America/New_York", 2028, 29, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			location, err := time.LoadLocation(tc.zone)
			require.NoError(t, err)
			defaultLocation := location
			if tc.explicit {
				defaultLocation = time.UTC
			}
			clock := clockwork.NewFakeClockAt(time.Date(tc.year, time.January, 30, 0, 0, 0, 0, time.UTC))
			s := New(gocron.WithClock(clock), gocron.WithLocation(defaultLocation))
			t.Cleanup(func() { require.NoError(t, s.Stop()) })
			job := s.LastDayOfMonth("23:30")
			if tc.explicit {
				job = job.Timezone(tc.zone)
			}
			job.Do(func(context.Context) error { return nil })
			require.NoError(t, job.Error())
			runs, err := job.Job().NextRuns(4)
			require.NoError(t, err)
			require.Len(t, runs, 4)
			for i, day := range []int{31, tc.feb, 31, 30} {
				want := time.Date(tc.year, time.Month(i+1), day, 23, 30, 0, 0, location)
				require.True(t, want.Equal(runs[i]), "expected %s, got %s", want, runs[i])
			}
		})
	}
}

// TestMonthEndInvalidZone verifies that unsupported zones fail at registration.
func TestMonthEndInvalidZone(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	job := s.LastDayOfMonth("23:30").Timezone("No/Such_Zone").Do(func(context.Context) error { return nil })
	require.ErrorIs(t, job.Error(), gocron.ErrCronJobParse)
	require.Nil(t, job.Job())
}

// TestInvalidCalendarWindows verifies that impossible times fail at the fluent boundary.
func TestInvalidCalendarWindows(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	invalidHour := s.EveryMinute().Between("25:00", "03:00").Do(func(context.Context) error { return nil })
	require.ErrorContains(t, invalidHour.Error(), "hour must be between 0 and 23")
	require.Nil(t, invalidHour.Job())
	invalidMinute := s.EveryMinute().UnlessBetween("09:00", "12:60").Do(func(context.Context) error { return nil })
	require.ErrorContains(t, invalidMinute.Error(), "minute must be between 0 and 59")
	require.Nil(t, invalidMinute.Job())
	require.Empty(t, s.Jobs())
}

// TestOversizedFluentInterval verifies that a wrapped duration cannot register as a shorter interval.
func TestOversizedFluentInterval(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	count := int(2*(math.MaxInt64/int64(time.Hour)) + 2)
	for _, invalid := range []int{count, -count} {
		job := s.Every(invalid).Hours().Do(func(context.Context) error { return nil })
		require.ErrorContains(t, job.Error(), "exceeds the duration range")
		require.Nil(t, job.Job())
	}
	require.Empty(t, s.Jobs())
}

// TestCalendarRejectsMalformedMonthEnd verifies an incomplete expression reaches native validation.
func TestCalendarRejectsMalformedMonthEnd(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	job := s.Cron("15 L * *").Do(func(context.Context) error { return nil })
	require.ErrorIs(t, job.Error(), gocron.ErrCronJobParse)
	require.Nil(t, job.Job())
}

// TestMonthEndExhaustion keeps a zero next run when the candidate schedule has ended.
func TestMonthEndExhaustion(t *testing.T) {
	schedule := monthEndCron{cron: exhaustedCron{}}
	require.True(t, schedule.Next(time.Now()).IsZero())
}

// exhaustedCron represents a schedule with no future candidate.
type exhaustedCron struct{ gocron.Cron }

// Next signals that no candidates remain.
func (exhaustedCron) Next(time.Time) time.Time { return time.Time{} }

// TestCalendarRejectsBothWindowEndpoints exercises validation before any task can register.
func TestCalendarRejectsBothWindowEndpoints(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	require.ErrorContains(t, s.Between("09:00", "25:00").Error(), "Between end time")
	require.ErrorContains(t, s.UnlessBetween("25:00", "18:00").Error(), "UnlessBetween start time")
	require.Empty(t, s.Jobs())
}

// TestCronTimezoneTakesPrecedence verifies the calendar filter shares the explicit cron zone.
func TestCronTimezoneTakesPrecedence(t *testing.T) {
	s := New(gocron.WithLocation(time.UTC))
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	events := make(chan JobEvent, 2)
	s.Observe(JobObserverFunc(func(_ context.Context, event JobEvent) { events <- event }))
	job := s.Cron("  CRON_TZ=Asia/Tokyo	30 8 * * *").Timezone("No/Such_Zone").Weekdays().WithNowFunc(func() time.Time {
		return time.Date(2026, time.November, 29, 23, 30, 0, 0, time.UTC)
	}).Do(func(context.Context) error { return nil })
	require.NoError(t, job.Error())
	require.NoError(t, job.Job().RunNow())
	require.Equal(t, JobStarted, receive(t, events).Type)
}

// TestInvalidCronTimezoneDirectivesReturnErrors verifies malformed directives never reach the native parser.
func TestInvalidCronTimezoneDirectivesReturnErrors(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	for _, expression := range []string{"CRON_TZ=UTC", " TZ=UTC\t ", "TZ= 30 8 * * *", "CRON_TZ=No/Such_Zone 30 8 * * *"} {
		t.Run(expression, func(t *testing.T) {
			job := s.Cron(expression).Do(func(context.Context) error { return nil })
			require.ErrorIs(t, job.Error(), gocron.ErrCronJobParse)
			require.Nil(t, job.Job())
		})
	}
	require.Empty(t, s.Jobs())
}

// TestInvalidIntervalTimezoneAndWeekdayRejectRegistration verifies invalid calendar rules are explicit errors.
func TestInvalidIntervalTimezoneAndWeekdayRejectRegistration(t *testing.T) {
	s := New()
	t.Cleanup(func() { require.NoError(t, s.Stop()) })
	task := func(context.Context) error { return nil }
	zone := s.EveryMinute().Timezone("No/Such_Zone").Weekdays().Do(task)
	require.ErrorContains(t, zone.Error(), "invalid schedule timezone")
	require.Nil(t, zone.Job())
	day := s.EveryMinute().Days(time.Monday, time.Weekday(7)).Do(task)
	require.ErrorContains(t, day.Error(), "invalid weekday 7")
	require.Nil(t, day.Job())
	require.Empty(t, s.Jobs())
}
