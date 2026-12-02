package timebucket

import "time"

const (
	DayKey        = "2006-01-02"
	HourKey       = "2006-01-02T15"
	QuarterKey    = "2006-01-02T15:04"
	RetentionDays = 32
)

type Counter struct {
	Downloaded int64 `json:"downloaded"`
	Uploaded   int64 `json:"uploaded"`
}

func (c Counter) Add(v Counter) Counter {
	return Counter{c.Downloaded + v.Downloaded, c.Uploaded + v.Uploaded}
}

func (c Counter) Sub(v Counter) Counter {
	return Counter{max(0, c.Downloaded-v.Downloaded), max(0, c.Uploaded-v.Uploaded)}
}

type Series struct {
	Day     func(string) Counter
	Hour    func(string) Counter
	Quarter func(string) Counter
}

func Quarter(t time.Time) string { return t.UTC().Truncate(15 * time.Minute).Format(QuarterKey) }

func CivilStart(y int, m time.Month, d int, loc *time.Location) time.Time {
	civil := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	if loc == time.UTC {
		return civil
	}
	for t, limit := civil.Add(-36*time.Hour), civil.Add(36*time.Hour); t.Before(limit); {
		_, offset := t.In(loc).Zone()
		_, until := t.In(loc).ZoneBounds()
		if until.IsZero() || until.After(limit) {
			until = limit
		}
		candidate := civil.Add(-time.Duration(offset) * time.Second)
		if candidate.Before(t) {
			candidate = t
		}
		if candidate.Before(until) {
			local := candidate.In(loc)
			if local.Format(DayKey) >= civil.Format(DayKey) {
				return local
			}
		}
		t = until
	}
	return time.Date(y, m, d, 0, 0, 0, 0, loc)
}

func DayStart(t time.Time) time.Time { return CivilStart(t.Year(), t.Month(), t.Day(), t.Location()) }
func ShiftDay(t time.Time, days int) time.Time {
	return CivilStart(t.Year(), t.Month(), t.Day()+days, t.Location())
}
func MonthStart(t time.Time) time.Time { return CivilStart(t.Year(), t.Month(), 1, t.Location()) }
func HourStart(t time.Time) time.Time {
	start := DayStart(t)
	return start.Add(t.Sub(start).Truncate(time.Hour))
}

func portion(c Counter, start, end, from, to time.Time) Counter {
	if !from.Before(to) {
		return Counter{}
	}
	if !from.After(start) && !to.Before(end) {
		return c
	}
	d := int64(end.Sub(start) / time.Second)
	a := int64(from.Sub(start) / time.Second)
	b := int64(to.Sub(start) / time.Second)
	if d <= 0 {
		return Counter{}
	}
	part := func(n int64, x int64) int64 { return (n/d)*x + (n%d)*x/d }
	return Counter{part(c.Downloaded, b) - part(c.Downloaded, a), part(c.Uploaded, b) - part(c.Uploaded, a)}
}

func overlap(start, end, from, to time.Time) (time.Time, time.Time) {
	if start.After(from) {
		from = start
	}
	if end.Before(to) {
		to = end
	}
	return from, to
}

func (s Series) Sum(from, to time.Time) (Counter, bool) {
	if !from.Before(to) {
		return Counter{}, false
	}
	from, to = from.UTC(), to.UTC()
	var total Counter
	estimated := false
	for day := DayStart(from); day.Before(to); day = day.AddDate(0, 0, 1) {
		end := day.AddDate(0, 0, 1)
		a, b := overlap(day, end, from, to)
		daily := s.Day(day.Format(DayKey))
		if a.Equal(day) && b.Equal(end) {
			total = total.Add(daily)
			continue
		}
		var known Counter
		for hour := day; hour.Before(end); hour = hour.Add(time.Hour) {
			hourly := s.Hour(hour.Format(HourKey))
			known = known.Add(hourly)
			ha, hb := overlap(hour, hour.Add(time.Hour), a, b)
			if !ha.Before(hb) {
				continue
			}
			if ha.Equal(hour) && hb.Equal(hour.Add(time.Hour)) {
				total = total.Add(hourly)
				continue
			}
			var fine Counter
			for q := hour; q.Before(hour.Add(time.Hour)); q = q.Add(15 * time.Minute) {
				v := s.Quarter(q.Format(QuarterKey))
				fine = fine.Add(v)
				qa, qb := overlap(q, q.Add(15*time.Minute), ha, hb)
				if !qa.Before(qb) {
					continue
				}
				if v != (Counter{}) && (!qa.Equal(q) || !qb.Equal(q.Add(15*time.Minute))) {
					estimated = true
				}
				total = total.Add(portion(v, q, q.Add(15*time.Minute), qa, qb))
			}
			residual := hourly.Sub(fine)
			if residual != (Counter{}) {
				estimated = true
				total = total.Add(portion(residual, hour, hour.Add(time.Hour), ha, hb))
			}
		}
		residual := daily.Sub(known)
		if residual != (Counter{}) {
			estimated = true
			total = total.Add(portion(residual, day, end, a, b))
		}
	}
	return total, estimated
}
