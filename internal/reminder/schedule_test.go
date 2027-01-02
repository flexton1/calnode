package reminder

import (
	"testing"
	"time"
)

func TestRunAt(t *testing.T) {
	now := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name          string
		startAt       time.Time
		minutesBefore int
		wantOK        bool
		wantRunAt     time.Time
	}{
		{"3-hour reminder keeps its time", now.Add(4 * time.Hour), 180, true, now.Add(time.Hour)},
		{"booking inside the window skips it", now.Add(2 * time.Hour), 180, false, time.Time{}},
		{"30-minute reminder keeps its time", now.Add(2 * time.Hour), 30, true, now.Add(90 * time.Minute)},
		{"just late, inside grace, runs now", now.Add(28 * time.Minute), 30, true, now},
		{"exactly at the grace edge runs now", now.Add(30*time.Minute - grace), 30, true, now},
		{"past the grace window is skipped", now.Add(30*time.Minute - grace - time.Second), 30, false, time.Time{}},
		{"already started is skipped", now.Add(-time.Minute), 1, false, time.Time{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := runAt(tc.startAt, tc.minutesBefore, now)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if ok && !got.Equal(tc.wantRunAt) {
				t.Errorf("run_at = %s, want %s", got, tc.wantRunAt)
			}
		})
	}
}
