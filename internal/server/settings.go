package server

import (
	"encoding/json"
	"fmt"
	"regexp"
	"time"

	"github.com/jld2015/wavio/internal/model"
)

// Settings are the principal's delivery policy. The server enforces them;
// agents only send hints (urgency, not_before).
type Settings struct {
	Timezone      string      `json:"timezone"`
	QuietHours    *QuietHours `json:"quiet_hours"`
	Breakthrough  []string    `json:"breakthrough"`
	ReminderHours int         `json:"reminder_hours"`
	EscalateAfter int         `json:"escalate_after"`
	DailyLimit    int         `json:"daily_limit"`
	// LockScreen tells apps what a notification may show before unlocking:
	// "generic" ("Something is waiting") or "title" (the agent, and the
	// Ask's title unless it is private: push.go, privateAsk).
	LockScreen string `json:"lock_screen"`
	// OfflineAlertHours: apps raise a local alert when they have not synced
	// for this long, so a dead server is noticed without another channel.
	OfflineAlertHours int `json:"offline_alert_hours"`
}

type QuietHours struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

// DefaultSettings follows the owner's rules: asleep 23:00 to 07:00, only
// critical breaks through, ten Asks a day per agent, a reminder a day,
// notifications that say who is asking and what (private Asks excepted).
func DefaultSettings() Settings {
	return Settings{
		Timezone:          "Africa/Johannesburg",
		QuietHours:        &QuietHours{Start: "23:00", End: "07:00"},
		Breakthrough:      []string{"critical"},
		ReminderHours:     24,
		EscalateAfter:     5,
		DailyLimit:        10,
		LockScreen:        "title",
		OfflineAlertHours: 6,
	}
}

var hhmm = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

func (s *Settings) validate() error {
	if _, err := time.LoadLocation(s.Timezone); err != nil || s.Timezone == "" {
		return fmt.Errorf("timezone must be an IANA name, such as Africa/Johannesburg")
	}
	if q := s.QuietHours; q != nil {
		if !hhmm.MatchString(q.Start) || !hhmm.MatchString(q.End) || q.Start == q.End {
			return fmt.Errorf("quiet_hours start and end are different HH:MM times")
		}
	}
	for _, u := range s.Breakthrough {
		if !model.In(u, model.Urgencies) {
			return fmt.Errorf("breakthrough lists urgencies: low, normal, critical")
		}
	}
	if s.ReminderHours < 1 || s.ReminderHours > 24*14 {
		return fmt.Errorf("reminder_hours is 1 to 336")
	}
	if s.EscalateAfter < 1 || s.EscalateAfter > 100 {
		return fmt.Errorf("escalate_after is 1 to 100")
	}
	if s.DailyLimit < 1 || s.DailyLimit > 1000 {
		return fmt.Errorf("daily_limit is 1 to 1000")
	}
	if s.LockScreen != "generic" && s.LockScreen != "title" {
		return fmt.Errorf("lock_screen is generic or title")
	}
	if s.OfflineAlertHours < 1 || s.OfflineAlertHours > 168 {
		return fmt.Errorf("offline_alert_hours is 1 to 168")
	}
	return nil
}

func parseSettings(raw string) Settings {
	st := DefaultSettings()
	json.Unmarshal([]byte(raw), &st)
	return st
}

func (s *Settings) loc() *time.Location {
	l, err := time.LoadLocation(s.Timezone)
	if err != nil {
		return time.UTC
	}
	return l
}

func minutes(hm string) int {
	var h, m int
	fmt.Sscanf(hm, "%d:%d", &h, &m)
	return h*60 + m
}

// Quiet reports whether t falls in the principal's quiet hours.
func (s *Settings) Quiet(t time.Time) bool {
	if s.QuietHours == nil {
		return false
	}
	lt := t.In(s.loc())
	now := lt.Hour()*60 + lt.Minute()
	start, end := minutes(s.QuietHours.Start), minutes(s.QuietHours.End)
	if start < end {
		return now >= start && now < end
	}
	return now >= start || now < end
}

// BreaksThrough reports whether an urgency may be delivered in quiet hours.
func (s *Settings) BreaksThrough(urgency string) bool { return model.In(urgency, s.Breakthrough) }

// DayStart is local midnight of t's day, for daily limits.
func (s *Settings) DayStart(t time.Time) time.Time {
	lt := t.In(s.loc())
	return time.Date(lt.Year(), lt.Month(), lt.Day(), 0, 0, 0, 0, lt.Location())
}
