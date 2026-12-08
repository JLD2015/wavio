package server

import (
	"testing"
	"time"
)

func TestQuiet(t *testing.T) {
	s := DefaultSettings()
	sast := time.FixedZone("SAST", 2*3600)
	cases := map[string]bool{"22:59": false, "23:00": true, "03:00": true, "06:59": true, "07:00": false, "12:00": false}
	for hm, want := range cases {
		tm, _ := time.ParseInLocation("2006-01-02 15:04", "2026-12-08 "+hm, sast)
		if got := s.Quiet(tm); got != want {
			t.Errorf("%s: got %v", hm, got)
		}
	}
	s.QuietHours = &QuietHours{Start: "13:00", End: "14:00"}
	tm, _ := time.ParseInLocation("2006-01-02 15:04", "2026-12-08 13:30", sast)
	if !s.Quiet(tm) {
		t.Error("daytime window")
	}
	if err := s.validate(); err != nil {
		t.Error(err)
	}
}
