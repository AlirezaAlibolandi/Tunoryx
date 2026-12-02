package timebucket

import (
	"testing"
	"time"
	_ "time/tzdata"
)

func location(t *testing.T, name string) *time.Location {
	t.Helper()
	l, e := time.LoadLocation(name)
	if e != nil {
		t.Fatal(e)
	}
	return l
}
func instant(t *testing.T, v string) time.Time {
	t.Helper()
	d, e := time.Parse(time.RFC3339, v)
	if e != nil {
		t.Fatal(e)
	}
	return d
}
func TestLocalCalendarBoundaries(t *testing.T) {
	for _, tc := range []struct {
		zone, now, want string
		duration        time.Duration
	}{
		{"Asia/Tehran", "2026-12-01T22:00:00Z", "2026-12-01T20:30:00Z", 24 * time.Hour},
		{"Asia/Kathmandu", "2026-12-01T22:00:00Z", "2026-12-01T18:15:00Z", 24 * time.Hour},
		{"Europe/Berlin", "2026-03-29T12:00:00Z", "2026-03-28T23:00:00Z", 23 * time.Hour},
		{"Europe/Berlin", "2026-10-25T12:00:00Z", "2026-10-24T22:00:00Z", 25 * time.Hour},
		{"Australia/Lord_Howe", "2026-10-04T06:00:00Z", "2026-10-03T13:30:00Z", 23*time.Hour + 30*time.Minute},
		{"America/Santiago", "2024-09-08T12:00:00Z", "2024-09-08T04:00:00Z", 23 * time.Hour},
	} {
		t.Run(tc.zone+tc.now, func(t *testing.T) {
			now := instant(t, tc.now).In(location(t, tc.zone))
			day := DayStart(now)
			if !day.Equal(instant(t, tc.want)) || ShiftDay(day, 1).Sub(day) != tc.duration {
				t.Fatal(day, ShiftDay(day, 1), tc.duration)
			}
		})
	}
}
func TestLocalUsageMixedResolutionConservesTotals(t *testing.T) {
	d, h, q := map[string]Counter{}, map[string]Counter{}, map[string]Counter{}
	s := Series{func(k string) Counter { return d[k] }, func(k string) Counter { return h[k] }, func(k string) Counter { return q[k] }}
	at := instant(t, "2026-12-01T20:00:00Z")
	d[at.Format(DayKey)] = Counter{141, 81}
	h[at.Format(HourKey)] = Counter{141, 81}
	q[Quarter(at.Add(30*time.Minute))] = Counter{40, 20}
	boundary := instant(t, "2026-12-01T20:30:00Z")
	before, a := s.Sum(at, boundary)
	after, b := s.Sum(boundary, at.Add(time.Hour))
	if before != (Counter{50, 30}) || after != (Counter{91, 51}) || !a || !b || before.Add(after) != (Counter{141, 81}) {
		t.Fatal(before, after, a, b)
	}
	h = map[string]Counter{}
	q = map[string]Counter{}
	left, a := s.Sum(DayStart(at), boundary)
	right, b := s.Sum(boundary, ShiftDay(at, 1))
	if !a || !b || left.Add(right) != d[at.Format(DayKey)] {
		t.Fatal(left, right, a, b)
	}
	whole, approx := s.Sum(DayStart(at), ShiftDay(at, 1))
	if whole != d[at.Format(DayKey)] || approx {
		t.Fatal(whole, approx)
	}
}
func TestLocalUsageQuarterAccuracy(t *testing.T) {
	d, h, q := map[string]Counter{}, map[string]Counter{}, map[string]Counter{}
	s := Series{func(k string) Counter { return d[k] }, func(k string) Counter { return h[k] }, func(k string) Counter { return q[k] }}
	at := instant(t, "2026-12-01T20:00:00Z")
	for i, v := range []int64{11, 22, 44, 88} {
		stamp := at.Add(time.Duration(i) * 15 * time.Minute)
		c := Counter{v, v * 2}
		d[stamp.Format(DayKey)] = d[stamp.Format(DayKey)].Add(c)
		h[stamp.Format(HourKey)] = h[stamp.Format(HourKey)].Add(c)
		q[Quarter(stamp)] = c
	}
	loc := location(t, "Asia/Tehran")
	now := at.Add(time.Hour).In(loc)
	day := DayStart(now)
	v, estimated := s.Sum(day, ShiftDay(day, 1))
	if v != (Counter{132, 264}) || estimated {
		t.Fatal(v, estimated)
	}
	prev, estimated := s.Sum(ShiftDay(day, -1), day)
	if prev != (Counter{33, 66}) || estimated {
		t.Fatal(prev, estimated)
	}
}
