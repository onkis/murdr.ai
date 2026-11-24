package model_test

import (
	"testing"
	"time"

	"tiga-bot/pkg/model"

	"github.com/stretchr/testify/require"
)

func scheduleAt(frequency, timezone string, startsAt time.Time) model.AgentTaskSchedule {
	return model.AgentTaskSchedule{
		Frequency: frequency,
		Interval:  1,
		Timezone:  timezone,
		StartsAt:  startsAt,
		EndType:   model.AgentScheduleEndNever,
	}
}

func validSchedule() model.AgentTaskSchedule {
	return scheduleAt(model.AgentScheduleFrequencyDaily, "UTC", time.Date(2025, 1, 2, 9, 0, 0, 0, time.UTC))
}

func TestAgentScheduledTaskValidation(t *testing.T) {
	t.Run("rejects blank prompt", func(t *testing.T) {
		task := model.AgentScheduledTask{Name: "Morning scan", Prompt: " ", Schedule: validSchedule()}
		require.ErrorContains(t, task.PrepareSchedule(time.Date(2025, 1, 1, 13, 0, 0, 0, time.UTC)), "prompt is required")
	})

	t.Run("accepts email notification", func(t *testing.T) {
		task := model.AgentScheduledTask{
			Name: "Morning scan", Prompt: "Find accounts.", Schedule: validSchedule(),
			Notification: model.AgentScheduledTaskNotificationConfig{Enabled: true, Channel: "email", EmailAddress: "owner@example.com"},
		}
		require.NoError(t, task.PrepareSchedule(time.Date(2025, 1, 1, 13, 0, 0, 0, time.UTC)))
	})

	t.Run("rejects Slack notification", func(t *testing.T) {
		task := model.AgentScheduledTask{
			Name: "Morning scan", Prompt: "Find accounts.", Schedule: validSchedule(),
			Notification: model.AgentScheduledTaskNotificationConfig{Enabled: true, Channel: "slack"},
		}
		require.ErrorContains(t, task.PrepareSchedule(time.Date(2025, 1, 1, 13, 0, 0, 0, time.UTC)), "notification channel must be email")
	})

	tests := []struct {
		name     string
		mutate   func(*model.AgentTaskSchedule)
		wantText string
	}{
		{"invalid frequency", func(s *model.AgentTaskSchedule) { s.Frequency = "fortnightly" }, "invalid frequency"},
		{"invalid interval", func(s *model.AgentTaskSchedule) { s.Interval = -1 }, "interval must be at least 1"},
		{"invalid timezone", func(s *model.AgentTaskSchedule) { s.Timezone = "Mars/Olympus" }, "IANA timezone"},
		{"weekly requires days", func(s *model.AgentTaskSchedule) {
			s.Frequency = model.AgentScheduleFrequencyWeekly
			s.DaysOfWeek = nil
		}, "days_of_week is required"},
		{"monthly allows only real day range", func(s *model.AgentTaskSchedule) {
			s.Frequency = model.AgentScheduleFrequencyMonthly
			s.MonthlyMode = model.AgentScheduleMonthlyByDate
			s.DayOfMonth = 32
		}, "day_of_month must be between 1 and 31"},
		{"ordinal monthly validates ordinal", func(s *model.AgentTaskSchedule) {
			s.Frequency = model.AgentScheduleFrequencyMonthly
			s.MonthlyMode = model.AgentScheduleMonthlyByWeekday
			s.MonthlyWeekday = 1
			s.MonthlyOrdinal = 6
		}, "monthly_ordinal"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			schedule := validSchedule()
			tt.mutate(&schedule)
			require.ErrorContains(t, schedule.Validate(), tt.wantText)
		})
	}
}

func TestAgentTaskScheduleNextRunAfter(t *testing.T) {
	t.Run("one time", func(t *testing.T) {
		start := time.Date(2025, 1, 2, 14, 0, 0, 0, time.UTC)
		s := scheduleAt(model.AgentScheduleFrequencyOnce, "America/New_York", start)
		next, err := s.NextRunAfter(start.Add(-time.Minute), 0)
		require.NoError(t, err)
		require.Equal(t, start, next)
		next, err = s.NextRunAfter(start, 1)
		require.NoError(t, err)
		require.True(t, next.IsZero())
	})

	t.Run("hourly uses elapsed time across DST", func(t *testing.T) {
		start := time.Date(2025, 3, 9, 6, 30, 0, 0, time.UTC)
		s := scheduleAt(model.AgentScheduleFrequencyHourly, "America/New_York", start)
		s.Interval = 2
		next, err := s.NextRunAfter(start, 0)
		require.NoError(t, err)
		require.Equal(t, time.Date(2025, 3, 9, 8, 30, 0, 0, time.UTC), next)
	})

	t.Run("daily keeps local wall time", func(t *testing.T) {
		start := time.Date(2025, 3, 8, 14, 0, 0, 0, time.UTC)
		s := scheduleAt(model.AgentScheduleFrequencyDaily, "America/New_York", start)
		next, err := s.NextRunAfter(start, 0)
		require.NoError(t, err)
		require.Equal(t, time.Date(2025, 3, 9, 13, 0, 0, 0, time.UTC), next)
	})

	t.Run("spring forward advances nonexistent time", func(t *testing.T) {
		start := time.Date(2025, 3, 8, 7, 30, 0, 0, time.UTC) // 02:30 EST
		s := scheduleAt(model.AgentScheduleFrequencyDaily, "America/New_York", start)
		next, err := s.NextRunAfter(start, 0)
		require.NoError(t, err)
		require.Equal(t, time.Date(2025, 3, 9, 7, 0, 0, 0, time.UTC), next) // 03:00 EDT
	})

	t.Run("fall back chooses first duplicate", func(t *testing.T) {
		start := time.Date(2025, 11, 1, 5, 30, 0, 0, time.UTC) // 01:30 EDT
		s := scheduleAt(model.AgentScheduleFrequencyDaily, "America/New_York", start)
		next, err := s.NextRunAfter(start, 0)
		require.NoError(t, err)
		require.Equal(t, time.Date(2025, 11, 2, 5, 30, 0, 0, time.UTC), next)
	})

	t.Run("weekly multiple days", func(t *testing.T) {
		start := time.Date(2025, 1, 6, 14, 0, 0, 0, time.UTC)
		s := scheduleAt(model.AgentScheduleFrequencyWeekly, "America/New_York", start)
		s.DaysOfWeek = []int{1, 5}
		next, err := s.NextRunAfter(time.Date(2025, 1, 6, 15, 0, 0, 0, time.UTC), 0)
		require.NoError(t, err)
		require.Equal(t, time.Date(2025, 1, 10, 14, 0, 0, 0, time.UTC), next)
	})

	t.Run("monthly fourth and last weekday", func(t *testing.T) {
		start := time.Date(2025, 1, 6, 14, 0, 0, 0, time.UTC)
		s := scheduleAt(model.AgentScheduleFrequencyMonthly, "America/New_York", start)
		s.MonthlyMode = model.AgentScheduleMonthlyByWeekday
		s.MonthlyWeekday = 1
		s.MonthlyOrdinal = 4
		next, err := s.NextRunAfter(start, 0)
		require.NoError(t, err)
		require.Equal(t, time.Date(2025, 1, 27, 14, 0, 0, 0, time.UTC), next)
		s.MonthlyOrdinal = -1
		next, err = s.NextRunAfter(time.Date(2025, 2, 1, 0, 0, 0, 0, time.UTC), 0)
		require.NoError(t, err)
		require.Equal(t, time.Date(2025, 2, 24, 14, 0, 0, 0, time.UTC), next)
	})

	t.Run("monthly day 31 skips short months", func(t *testing.T) {
		start := time.Date(2025, 1, 31, 14, 0, 0, 0, time.UTC)
		s := scheduleAt(model.AgentScheduleFrequencyMonthly, "UTC", start)
		s.MonthlyMode = model.AgentScheduleMonthlyByDate
		s.DayOfMonth = 31
		next, err := s.NextRunAfter(start, 0)
		require.NoError(t, err)
		require.Equal(t, time.Date(2025, 3, 31, 14, 0, 0, 0, time.UTC), next)
	})

	t.Run("monthly recurrence with no valid date returns an error", func(t *testing.T) {
		start := time.Date(2025, 4, 1, 9, 0, 0, 0, time.UTC)
		s := scheduleAt(model.AgentScheduleFrequencyMonthly, "UTC", start)
		s.Interval = 12
		s.MonthlyMode = model.AgentScheduleMonthlyByDate
		s.DayOfMonth = 31
		_, err := s.NextRunAfter(start, 0)
		require.ErrorContains(t, err, "does not produce a valid future date")
	})

	t.Run("yearly leap day skips non-leap years", func(t *testing.T) {
		start := time.Date(2024, 2, 29, 14, 0, 0, 0, time.UTC)
		s := scheduleAt(model.AgentScheduleFrequencyYearly, "UTC", start)
		next, err := s.NextRunAfter(start, 0)
		require.NoError(t, err)
		require.Equal(t, time.Date(2028, 2, 29, 14, 0, 0, 0, time.UTC), next)
	})

	t.Run("end after count", func(t *testing.T) {
		s := validSchedule()
		s.EndType = model.AgentScheduleEndAfterCount
		s.OccurrenceLimit = 2
		next, err := s.NextRunAfter(time.Date(2025, 1, 2, 8, 0, 0, 0, time.UTC), 2)
		require.NoError(t, err)
		require.True(t, next.IsZero())
	})
}
