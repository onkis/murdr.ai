package model

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	AgentScheduleFrequencyOnce    = "once"
	AgentScheduleFrequencyHourly  = "hourly"
	AgentScheduleFrequencyDaily   = "daily"
	AgentScheduleFrequencyWeekly  = "weekly"
	AgentScheduleFrequencyMonthly = "monthly"
	AgentScheduleFrequencyYearly  = "yearly"

	AgentScheduleMonthlyByDate    = "day_of_month"
	AgentScheduleMonthlyByWeekday = "weekday"

	AgentScheduleEndNever      = "never"
	AgentScheduleEndOnDate     = "on_date"
	AgentScheduleEndAfterCount = "after_count"
)

type AgentTaskSchedule struct {
	Frequency       string    `json:"frequency"`
	Interval        int       `json:"interval"`
	Timezone        string    `json:"timezone"`
	StartsAt        time.Time `json:"starts_at"`
	DaysOfWeek      []int     `json:"days_of_week,omitempty"`
	MonthlyMode     string    `json:"monthly_mode,omitempty"`
	DayOfMonth      int       `json:"day_of_month,omitempty"`
	MonthlyWeekday  int       `json:"monthly_weekday,omitempty"`
	MonthlyOrdinal  int       `json:"monthly_ordinal,omitempty"`
	EndType         string    `json:"end_type"`
	EndDate         string    `json:"end_date,omitempty"`
	OccurrenceLimit int       `json:"occurrence_limit,omitempty"`

	// Legacy fields are retained only so the one-time migration can decode
	// schedules created before explicit start dates and timezones existed.
	Minute    int    `json:"minute,omitempty"`
	TimeOfDay string `json:"time_of_day,omitempty"`
}

const (
	AgentScheduledTaskNotificationChannelEmail = "email"
)

type AgentScheduledTaskNotificationConfig struct {
	Enabled      bool   `json:"enabled"`
	Channel      string `json:"channel,omitempty"`
	EmailAddress string `json:"email_address,omitempty"`
}

func (s AgentTaskSchedule) Value() (driver.Value, error) {
	return json.Marshal(s)
}

func (s *AgentTaskSchedule) Scan(value interface{}) error {
	switch v := value.(type) {
	case nil:
		*s = AgentTaskSchedule{}
		return nil
	case []byte:
		return json.Unmarshal(v, s)
	case string:
		return json.Unmarshal([]byte(v), s)
	default:
		return errors.New("type assertion to []byte failed")
	}
}

func (s AgentScheduledTaskNotificationConfig) Value() (driver.Value, error) {
	return json.Marshal(s)
}

func (s *AgentScheduledTaskNotificationConfig) Scan(value interface{}) error {
	switch v := value.(type) {
	case nil:
		*s = AgentScheduledTaskNotificationConfig{}
		return nil
	case []byte:
		return json.Unmarshal(v, s)
	case string:
		return json.Unmarshal([]byte(v), s)
	default:
		return errors.New("type assertion to []byte failed")
	}
}

func (s AgentScheduledTaskNotificationConfig) Normalized() AgentScheduledTaskNotificationConfig {
	s.Channel = strings.ToLower(strings.TrimSpace(s.Channel))
	s.EmailAddress = strings.TrimSpace(s.EmailAddress)
	if !s.Enabled {
		return AgentScheduledTaskNotificationConfig{}
	}
	return s
}

func (s AgentScheduledTaskNotificationConfig) Validate() error {
	if !s.Enabled {
		return nil
	}
	switch s.Channel {
	case AgentScheduledTaskNotificationChannelEmail:
		if !strings.Contains(s.EmailAddress, "@") {
			return errors.New("a valid email_address is required for email notifications")
		}
	default:
		return errors.New("notification channel must be email")
	}
	return nil
}

func (s AgentTaskSchedule) Normalized() AgentTaskSchedule {
	if s.Interval == 0 {
		s.Interval = 1
	}
	s.Frequency = strings.ToLower(strings.TrimSpace(s.Frequency))
	s.Timezone = strings.TrimSpace(s.Timezone)
	if s.EndType == "" {
		s.EndType = AgentScheduleEndNever
	}
	if s.Frequency == AgentScheduleFrequencyMonthly && s.MonthlyMode == "" {
		s.MonthlyMode = AgentScheduleMonthlyByDate
	}
	if s.Frequency == AgentScheduleFrequencyWeekly {
		sort.Ints(s.DaysOfWeek)
	}
	return s
}

func (s AgentTaskSchedule) Validate() error {
	if s.StartsAt.IsZero() {
		return errors.New("starts_at is required")
	}
	if s.Timezone == "" {
		return errors.New("timezone is required")
	}
	if _, err := time.LoadLocation(s.Timezone); err != nil {
		return errors.New("timezone must be a valid IANA timezone")
	}
	if s.Interval < 1 {
		return errors.New("interval must be at least 1")
	}
	switch s.Frequency {
	case AgentScheduleFrequencyOnce:
	case AgentScheduleFrequencyHourly:
	case AgentScheduleFrequencyDaily:
	case AgentScheduleFrequencyWeekly:
		if len(s.DaysOfWeek) == 0 {
			return errors.New("days_of_week is required for weekly schedules")
		}
		seen := map[int]bool{}
		for _, d := range s.DaysOfWeek {
			if d < 0 || d > 6 {
				return errors.New("days_of_week values must be between 0 and 6")
			}
			if seen[d] {
				return errors.New("days_of_week values must be unique")
			}
			seen[d] = true
		}
	case AgentScheduleFrequencyMonthly:
		switch s.MonthlyMode {
		case AgentScheduleMonthlyByDate:
			if s.DayOfMonth < 1 || s.DayOfMonth > 31 {
				return errors.New("day_of_month must be between 1 and 31")
			}
		case AgentScheduleMonthlyByWeekday:
			if s.MonthlyWeekday < 0 || s.MonthlyWeekday > 6 {
				return errors.New("monthly_weekday must be between 0 and 6")
			}
			if (s.MonthlyOrdinal < 1 || s.MonthlyOrdinal > 5) && s.MonthlyOrdinal != -1 {
				return errors.New("monthly_ordinal must be 1 through 5 or -1")
			}
		default:
			return errors.New("invalid monthly_mode")
		}
	case AgentScheduleFrequencyYearly:
	default:
		return errors.New("invalid frequency")
	}
	switch s.EndType {
	case AgentScheduleEndNever:
	case AgentScheduleEndOnDate:
		if _, err := time.Parse("2006-01-02", s.EndDate); err != nil {
			return errors.New("end_date must use YYYY-MM-DD")
		}
	case AgentScheduleEndAfterCount:
		if s.OccurrenceLimit < 1 {
			return errors.New("occurrence_limit must be at least 1")
		}
	default:
		return errors.New("invalid end_type")
	}
	return nil
}

func (s AgentTaskSchedule) NextRunAfter(after time.Time, occurrenceCount int) (time.Time, error) {
	s = s.Normalized()
	if err := s.Validate(); err != nil {
		return time.Time{}, err
	}
	if s.EndType == AgentScheduleEndAfterCount && occurrenceCount >= s.OccurrenceLimit {
		return time.Time{}, nil
	}
	loc, _ := time.LoadLocation(s.Timezone)
	afterLocal := after.In(loc)
	startLocal := s.StartsAt.In(loc)

	var next time.Time
	switch s.Frequency {
	case AgentScheduleFrequencyOnce:
		if after.Before(s.StartsAt) {
			next = s.StartsAt.UTC()
		}
	case AgentScheduleFrequencyHourly:
		next = s.nextHourlyRun(after, s.StartsAt)
	case AgentScheduleFrequencyDaily:
		next = s.nextDailyRun(afterLocal, startLocal, loc)
	case AgentScheduleFrequencyWeekly:
		next = s.nextWeeklyRun(afterLocal, startLocal, loc)
	case AgentScheduleFrequencyMonthly:
		var err error
		next, err = s.nextMonthlyRun(afterLocal, startLocal, loc)
		if err != nil {
			return time.Time{}, err
		}
	case AgentScheduleFrequencyYearly:
		next = s.nextYearlyRun(afterLocal, startLocal, loc)
	}
	if !next.IsZero() && s.EndType == AgentScheduleEndOnDate {
		end, _ := time.ParseInLocation("2006-01-02", s.EndDate, loc)
		end = end.AddDate(0, 0, 1)
		if !next.In(loc).Before(end) {
			return time.Time{}, nil
		}
	}
	return next, nil
}

func (s AgentTaskSchedule) nextHourlyRun(after, start time.Time) time.Time {
	if after.Before(start) {
		return start.UTC()
	}
	elapsedHours := int(after.Sub(start).Hours())
	cycles := elapsedHours / s.Interval
	candidate := start.Add(time.Duration(cycles*s.Interval) * time.Hour)
	for !candidate.After(after) {
		candidate = candidate.Add(time.Duration(s.Interval) * time.Hour)
	}
	return candidate.UTC()
}

func (s AgentTaskSchedule) nextDailyRun(afterLocal, startLocal time.Time, loc *time.Location) time.Time {
	hour, minute := startLocal.Hour(), startLocal.Minute()
	anchor := wallTime(startLocal.Year(), startLocal.Month(), startLocal.Day(), hour, minute, loc)
	if afterLocal.Before(anchor) {
		return anchor.UTC()
	}
	days := daysBetween(anchor, afterLocal)
	cycles := days / s.Interval
	date := anchor.AddDate(0, 0, cycles*s.Interval)
	candidate := wallTime(date.Year(), date.Month(), date.Day(), hour, minute, loc)
	for !candidate.After(afterLocal) {
		date = date.AddDate(0, 0, s.Interval)
		candidate = wallTime(date.Year(), date.Month(), date.Day(), hour, minute, loc)
	}
	return candidate.UTC()
}

func (s AgentTaskSchedule) nextWeeklyRun(afterLocal, startLocal time.Time, loc *time.Location) time.Time {
	hour, minute := startLocal.Hour(), startLocal.Minute()
	anchorWeek := weekStart(startLocal, loc)
	afterWeek := weekStart(afterLocal, loc)
	weeks := weeksBetween(anchorWeek, afterWeek)
	if weeks < 0 {
		weeks = 0
	}
	baseCycleWeeks := (weeks / s.Interval) * s.Interval
	for cycleOffset := baseCycleWeeks; ; cycleOffset += s.Interval {
		cycleStart := anchorWeek.AddDate(0, 0, cycleOffset*7)
		for _, day := range s.DaysOfWeek {
			candidate := cycleStart.AddDate(0, 0, day)
			candidate = wallTime(candidate.Year(), candidate.Month(), candidate.Day(), hour, minute, loc)
			if candidate.Before(startLocal) || !candidate.After(afterLocal) {
				continue
			}
			return candidate.UTC()
		}
	}
}

func (s AgentTaskSchedule) nextMonthlyRun(afterLocal, startLocal time.Time, loc *time.Location) (time.Time, error) {
	hour, minute := startLocal.Hour(), startLocal.Minute()
	months := monthsBetween(startLocal, afterLocal)
	if months < 0 {
		months = 0
	}
	cycle := (months / s.Interval) * s.Interval
	for range 4800 {
		base := time.Date(startLocal.Year(), startLocal.Month(), 1, 0, 0, 0, 0, loc).AddDate(0, cycle, 0)
		candidate, ok := s.monthlyCandidate(base.Year(), base.Month(), hour, minute, loc)
		if ok && !candidate.Before(startLocal) && candidate.After(afterLocal) {
			return candidate.UTC(), nil
		}
		cycle += s.Interval
	}
	return time.Time{}, errors.New("monthly schedule does not produce a valid future date")
}

func (s AgentTaskSchedule) monthlyCandidate(year int, month time.Month, hour, minute int, loc *time.Location) (time.Time, bool) {
	if s.MonthlyMode == AgentScheduleMonthlyByWeekday {
		if s.MonthlyOrdinal == -1 {
			last := time.Date(year, month+1, 0, 0, 0, 0, 0, loc)
			day := last.Day() - (int(last.Weekday())-s.MonthlyWeekday+7)%7
			return wallTime(year, month, day, hour, minute, loc), true
		}
		first := time.Date(year, month, 1, 0, 0, 0, 0, loc)
		day := 1 + (s.MonthlyWeekday-int(first.Weekday())+7)%7 + (s.MonthlyOrdinal-1)*7
		if time.Date(year, month, day, 0, 0, 0, 0, loc).Month() != month {
			return time.Time{}, false
		}
		return wallTime(year, month, day, hour, minute, loc), true
	}
	if time.Date(year, month, s.DayOfMonth, 0, 0, 0, 0, loc).Month() != month {
		return time.Time{}, false
	}
	return wallTime(year, month, s.DayOfMonth, hour, minute, loc), true
}

func (s AgentTaskSchedule) nextYearlyRun(afterLocal, startLocal time.Time, loc *time.Location) time.Time {
	for year := startLocal.Year(); ; year += s.Interval {
		if startLocal.Month() == time.February && startLocal.Day() == 29 && !isLeapYear(year) {
			continue
		}
		candidate := wallTime(year, startLocal.Month(), startLocal.Day(), startLocal.Hour(), startLocal.Minute(), loc)
		if !candidate.Before(startLocal) && candidate.After(afterLocal) {
			return candidate.UTC()
		}
	}
}

func isLeapYear(year int) bool {
	return year%400 == 0 || (year%4 == 0 && year%100 != 0)
}

// wallTime resolves calendar schedules using local wall-clock semantics. For a
// duplicated time it chooses the first occurrence; for a nonexistent time it
// advances to the first valid local minute.
func wallTime(year int, month time.Month, day, hour, minute int, loc *time.Location) time.Time {
	for shift := 0; shift <= 180; shift++ {
		wanted := time.Date(year, month, day, hour, minute+shift, 0, 0, time.UTC)
		wy, wm, wd := wanted.Date()
		wh, wmin, _ := wanted.Clock()
		nominal := time.Date(wy, wm, wd, wh, wmin, 0, 0, time.UTC)
		var first time.Time
		for offset := -14 * 60; offset <= 14*60; offset++ {
			candidate := nominal.Add(time.Duration(offset) * time.Minute)
			local := candidate.In(loc)
			if local.Year() == wy && local.Month() == wm && local.Day() == wd &&
				local.Hour() == wh && local.Minute() == wmin {
				if first.IsZero() || candidate.Before(first) {
					first = candidate
				}
			}
		}
		if !first.IsZero() {
			return first.In(loc)
		}
	}
	return time.Date(year, month, day, hour, minute, 0, 0, loc)
}

func ParseAgentScheduleLocalTime(raw, timezone string) (time.Time, error) {
	loc, err := time.LoadLocation(strings.TrimSpace(timezone))
	if err != nil {
		return time.Time{}, errors.New("timezone must be a valid IANA timezone")
	}
	local, err := time.Parse("2006-01-02T15:04", raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("starts_at must use YYYY-MM-DDTHH:MM (got %q)", raw)
	}
	return wallTime(local.Year(), local.Month(), local.Day(), local.Hour(), local.Minute(), loc).UTC(), nil
}

func dayNumber(t time.Time) int {
	y, m, d := t.Date()
	return int(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400)
}

func daysBetween(a, b time.Time) int {
	return dayNumber(b) - dayNumber(a)
}

func weekStart(t time.Time, loc *time.Location) time.Time {
	local := t.In(loc)
	y, m, d := local.Date()
	midnight := time.Date(y, m, d, 0, 0, 0, 0, loc)
	return midnight.AddDate(0, 0, -int(midnight.Weekday()))
}

func weeksBetween(a, b time.Time) int {
	return daysBetween(a, b) / 7
}

func monthsBetween(a, b time.Time) int {
	ay, am, _ := a.Date()
	by, bm, _ := b.Date()
	return (by-ay)*12 + int(bm-am)
}

type AgentScheduledTask struct {
	ID            uuid.UUID `gorm:"type:uuid;primaryKey" json:"id"`
	OrgId         uuid.UUID `gorm:"type:uuid;index" json:"org_id"`
	UserId        uuid.UUID `gorm:"type:uuid;index" json:"user_id"`
	AgentConfigId uuid.UUID `gorm:"type:uuid;index" json:"agent_config_id"`

	Name             string                               `gorm:"type:text" json:"name"`
	Prompt           string                               `gorm:"type:text" json:"prompt"`
	ClientRequestKey *string                              `gorm:"type:text" json:"-"`
	Enabled          bool                                 `gorm:"index:idx_agent_scheduled_tasks_due,priority:1" json:"enabled"`
	Schedule         AgentTaskSchedule                    `gorm:"type:jsonb;default:'{}';not null" json:"schedule"`
	Notification     AgentScheduledTaskNotificationConfig `gorm:"type:jsonb;default:'{}';not null" json:"notification"`

	NextRunAt       time.Time `gorm:"index:idx_agent_scheduled_tasks_due,priority:3" json:"next_run_at"`
	OccurrenceCount int       `gorm:"not null;default:0" json:"occurrence_count"`

	CreatedAt time.Time      `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt time.Time      `gorm:"autoUpdateTime" json:"updated_at"`
	DeletedAt gorm.DeletedAt `gorm:"index;index:idx_agent_scheduled_tasks_due,priority:2" json:"deleted_at"`
}

func (t *AgentScheduledTask) BeforeCreate(tx *gorm.DB) (err error) {
	if t.ID == uuid.Nil {
		t.ID = uuid.New()
	}
	t.Schedule = t.Schedule.Normalized()
	t.Notification = t.Notification.Normalized()
	return t.Validate()
}

func (t *AgentScheduledTask) BeforeSave(tx *gorm.DB) (err error) {
	t.Schedule = t.Schedule.Normalized()
	t.Notification = t.Notification.Normalized()
	return t.Validate()
}

func (t AgentScheduledTask) Validate() error {
	if strings.TrimSpace(t.Name) == "" {
		return errors.New("name is required")
	}
	if strings.TrimSpace(t.Prompt) == "" {
		return errors.New("prompt is required")
	}
	if err := t.Schedule.Validate(); err != nil {
		return err
	}
	return t.Notification.Validate()
}

func (t *AgentScheduledTask) PrepareSchedule(now time.Time) error {
	t.Name = strings.TrimSpace(t.Name)
	t.Prompt = strings.TrimSpace(t.Prompt)
	t.Schedule = t.Schedule.Normalized()
	t.Notification = t.Notification.Normalized()
	if err := t.Validate(); err != nil {
		return err
	}
	next, err := t.Schedule.NextRunAfter(now, t.OccurrenceCount)
	if err != nil {
		return err
	}
	if next.IsZero() {
		return errors.New("schedule has no future occurrences")
	}
	t.NextRunAt = next
	return nil
}
