package main

import (
	"testing"
	"time"
)

func TestWeeklyAnchorDate(t *testing.T) {
	for _, tc := range []struct{ date, event, want string }{
		{"2026-11-30", "schedule", "2026-11-29"},
		{"2026-11-29", "schedule", "2026-11-29"},
		{"2027-01-01", "schedule", "2026-12-27"},
		{"2026-11-30", "workflow_dispatch", "2026-11-30"},
		{"2026-11-30", "", "2026-11-30"},
	} {
		date, err := resolveDate(tc.date, "Asia/Shanghai")
		if err != nil {
			t.Fatal(err)
		}
		if got := weeklyAnchorDate(date, tc.event).Format(time.DateOnly); got != tc.want {
			t.Errorf("%s %s: got %s, want %s", tc.event, tc.date, got, tc.want)
		}
	}
}
