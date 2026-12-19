package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
	"tunoryx/internal/timebucket"
)

var trafficCategories = []string{"client_proxy", "client_direct", "health_check", "service_benchmark", "revalidation", "speed_test", "geoip_check", "calibration", "subscription_fetch", "diagnostics"}

type TrafficBytes struct {
	Downloaded int64 `json:"downloaded"`
	Uploaded   int64 `json:"uploaded"`
}

func (v TrafficBytes) total() int64 { return v.Downloaded + v.Uploaded }
func (v TrafficBytes) plus(w TrafficBytes) TrafficBytes {
	return TrafficBytes{v.Downloaded + w.Downloaded, v.Uploaded + w.Uploaded}
}

type TrafficBreakdown map[string]TrafficBytes
type trafficDisk struct {
	Started  time.Time                   `json:"started"`
	Total    TrafficBreakdown            `json:"total"`
	Hours    map[string]TrafficBreakdown `json:"hours"`
	Days     map[string]TrafficBreakdown `json:"days"`
	Quarters map[string]TrafficBreakdown `json:"quarters,omitempty"`
}
type TrafficLedger struct {
	mu              sync.Mutex
	flushMu         sync.Mutex
	path            string
	data            trafficDisk
	location        func() *time.Location
	revision, saved uint64
}
type TrafficBucket struct {
	Time       string           `json:"time"`
	Categories TrafficBreakdown `json:"categories"`
}
type TrafficReport struct {
	Started     time.Time        `json:"started"`
	TimeZone    string           `json:"timeZone"`
	LocalDate   string           `json:"localDate"`
	Estimated   bool             `json:"estimated"`
	Period      string           `json:"period"`
	Granularity string           `json:"granularity"`
	Categories  TrafficBreakdown `json:"categories"`
	Buckets     []TrafficBucket  `json:"buckets"`
	TodayTests  int64            `json:"todayTests"`
	BudgetMiB   int64            `json:"budgetMiB"`
}

func OpenTrafficLedger(path string) (*TrafficLedger, error) {
	l := &TrafficLedger{path: path, data: trafficDisk{Started: time.Now().UTC(), Total: TrafficBreakdown{}, Hours: map[string]TrafficBreakdown{}, Days: map[string]TrafficBreakdown{}}}
	b, err := os.ReadFile(path)
	if err == nil {
		if err = json.Unmarshal(b, &l.data); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if l.data.Started.IsZero() || l.data.Total == nil || l.data.Hours == nil || l.data.Days == nil {
		return nil, errors.New("invalid traffic ledger")
	}
	if l.data.Quarters == nil {
		l.data.Quarters = map[string]TrafficBreakdown{}
	}
	return l, nil
}
func (p *Pool) SetTrafficLedger(l *TrafficLedger) { p.accounting = l }
func (l *TrafficLedger) SetLocation(location func() *time.Location) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.location = location
}
func (l *TrafficLedger) zone() *time.Location {
	if l.location != nil {
		if loc := l.location(); loc != nil {
			return loc
		}
	}
	return time.UTC
}
func (l *TrafficLedger) series(category string) timebucket.Series {
	return timebucket.Series{
		Day:     func(k string) timebucket.Counter { return timebucket.Counter(l.data.Days[k][category]) },
		Hour:    func(k string) timebucket.Counter { return timebucket.Counter(l.data.Hours[k][category]) },
		Quarter: func(k string) timebucket.Counter { return timebucket.Counter(l.data.Quarters[k][category]) },
	}
}
func (l *TrafficLedger) rangeValues(start, end time.Time) (TrafficBreakdown, bool) {
	out := TrafficBreakdown{}
	estimated := false
	for _, category := range trafficCategories {
		v, approx := l.series(category).Sum(start, end)
		out[category] = TrafficBytes(v)
		estimated = estimated || approx
	}
	return out, estimated
}
func (l *TrafficLedger) todayTests(now time.Time) (int64, bool) {
	day := timebucket.DayStart(now)
	var total int64
	estimated := false
	for _, category := range []string{"health_check", "service_benchmark", "revalidation", "speed_test", "geoip_check", "calibration"} {
		v, approx := l.series(category).Sum(day, timebucket.ShiftDay(day, 1))
		total += v.Downloaded + v.Uploaded
		estimated = estimated || approx
	}
	return total, estimated
}
func (l *TrafficLedger) add(now time.Time, category string, down, up int64) {
	if l == nil || (down == 0 && up == 0) {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	v := TrafficBytes{down, up}
	now = now.UTC()
	h, d := now.Format("2006-01-02T15"), now.Format("2006-01-02")
	if l.data.Hours[h] == nil {
		l.data.Hours[h] = TrafficBreakdown{}
	}
	if l.data.Days[d] == nil {
		l.data.Days[d] = TrafficBreakdown{}
	}
	q := timebucket.Quarter(now)
	if l.data.Quarters[q] == nil {
		l.data.Quarters[q] = TrafficBreakdown{}
	}
	for _, m := range []TrafficBreakdown{l.data.Total, l.data.Hours[h], l.data.Days[d], l.data.Quarters[q]} {
		m[category] = m[category].plus(v)
	}
	l.revision++
}
func testBytes(m TrafficBreakdown) int64 {
	var total int64
	for _, k := range []string{"health_check", "service_benchmark", "revalidation", "speed_test", "geoip_check", "calibration"} {
		total += m[k].total()
	}
	return total
}
func (l *TrafficLedger) budgetReached(limit int64) bool {
	if l == nil || limit <= 0 {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	used, _ := l.todayTests(time.Now().In(l.zone()))
	return used >= limit*1048576
}
func (l *TrafficLedger) Flush() error {
	if l == nil {
		return nil
	}
	l.flushMu.Lock()
	defer l.flushMu.Unlock()
	l.mu.Lock()
	now := time.Now().UTC()
	h, d := now.AddDate(0, 0, -timebucket.RetentionDays).Format(timebucket.HourKey), now.AddDate(-5, 0, 0).Format(timebucket.DayKey)
	q := timebucket.Quarter(now.AddDate(0, 0, -timebucket.RetentionDays))
	for k := range l.data.Quarters {
		if k < q {
			delete(l.data.Quarters, k)
			l.revision++
		}
	}
	for k := range l.data.Hours {
		if k < h {
			delete(l.data.Hours, k)
			l.revision++
		}
	}
	for k := range l.data.Days {
		if k < d {
			delete(l.data.Days, k)
			l.revision++
		}
	}
	rev := l.revision
	if rev == l.saved {
		l.mu.Unlock()
		if _, e := os.Stat(l.path); e == nil {
			return nil
		}
		l.mu.Lock()
		rev = l.revision
	}
	b, e := json.Marshal(l.data)
	l.mu.Unlock()
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(l.path), ".traffic-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	e = errors.Join(e, f.Close())
	if e != nil {
		return e
	}
	if e = os.Rename(f.Name(), l.path); e != nil {
		return e
	}
	l.mu.Lock()
	l.saved = rev
	l.mu.Unlock()
	return nil
}
func (l *TrafficLedger) Run(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if e := l.Flush(); e != nil {
				log.Print("traffic ledger save failed: ", e)
			}
		}
	}
}
func (p *Pool) TrafficReport(period, from, to string) (TrafficReport, error) {
	p.mu.Lock()
	budget := p.resourceLocked().DailyTestMiB
	p.mu.Unlock()
	if p.accounting == nil {
		return TrafficReport{}, errors.New("traffic accounting unavailable")
	}
	return p.accounting.report(time.Now().UTC(), period, from, to, budget)
}
func (l *TrafficLedger) report(now time.Time, period, from, to string, budget int64) (TrafficReport, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	loc := l.zone()
	now = now.In(loc)
	day := timebucket.DayStart(now)
	start, end := day, timebucket.ShiftDay(day, 1)
	hourly := false
	switch period {
	case "today":
		hourly = true
		end = minTime(end, timebucket.HourStart(now).Add(time.Hour))
	case "24h":
		hourly = true
		start = timebucket.HourStart(now).Add(-23 * time.Hour)
		end = start.Add(24 * time.Hour)
	case "7d":
		start = timebucket.ShiftDay(day, -6)
	case "30d", "all":
		start = timebucket.ShiftDay(day, -29)
	case "month":
		start = timebucket.MonthStart(now)
	case "year":
		start = timebucket.CivilStart(now.Year(), 1, 1, loc)
	case "custom":
		first, e := time.Parse(timebucket.DayKey, from)
		if e != nil {
			return TrafficReport{}, e
		}
		last, e := time.Parse(timebucket.DayKey, to)
		if e != nil || last.Before(first) || to > now.Format(timebucket.DayKey) || last.Sub(first) > 365*24*time.Hour || from < now.AddDate(-5, 0, 0).Format(timebucket.DayKey) {
			return TrafficReport{}, errors.New("invalid date range")
		}
		start = timebucket.CivilStart(first.Year(), first.Month(), first.Day(), loc)
		end = timebucket.CivilStart(last.Year(), last.Month(), last.Day()+1, loc)
	default:
		return TrafficReport{}, errors.New("invalid period")
	}
	tests, approx := l.todayTests(now)
	r := TrafficReport{Started: l.data.Started, TimeZone: loc.String(), LocalDate: now.Format(timebucket.DayKey), Estimated: approx, Period: period, Granularity: "day", Categories: TrafficBreakdown{}, Buckets: []TrafficBucket{}, TodayTests: tests, BudgetMiB: budget}
	if hourly {
		r.Granularity = "hour"
	}
	for t := start; t.Before(end); {
		var next time.Time
		if hourly {
			next = t.Add(time.Hour)
		} else {
			next = timebucket.ShiftDay(t, 1)
		}
		next = minTime(next, end)
		v, approx := l.rangeValues(t, next)
		r.Estimated = r.Estimated || approx
		for _, c := range trafficCategories {
			r.Categories[c] = r.Categories[c].plus(v[c])
		}
		r.Buckets = append(r.Buckets, TrafficBucket{t.Format(time.RFC3339), v})
		t = next
	}
	if period == "all" {
		for _, c := range trafficCategories {
			r.Categories[c] = l.data.Total[c]
		}
	}
	return r, nil
}

type trafficCategoryKey struct{}

func WithTrafficCategory(ctx context.Context, category string) context.Context {
	return context.WithValue(ctx, trafficCategoryKey{}, category)
}
func trafficCategory(ctx context.Context, fallback string) string {
	if v, ok := ctx.Value(trafficCategoryKey{}).(string); ok {
		return v
	}
	if IsPortalDiagnostic(ctx) {
		return "diagnostics"
	}
	return fallback
}

type accountedConn struct {
	net.Conn
	ledger   *TrafficLedger
	category string
}

func (c *accountedConn) Read(b []byte) (int, error) {
	n, e := c.Conn.Read(b)
	if n > 0 {
		c.ledger.add(time.Now(), c.category, int64(n), 0)
	}
	return n, e
}
func (c *accountedConn) Write(b []byte) (int, error) {
	n, e := c.Conn.Write(b)
	if n > 0 {
		c.ledger.add(time.Now(), c.category, 0, int64(n))
	}
	return n, e
}
func (c *accountedConn) CloseWrite() error {
	if v, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return v.CloseWrite()
	}
	return nil
}
func (p *Pool) accountConn(_ context.Context, c net.Conn, category string) net.Conn {
	if p.accounting == nil {
		return c
	}
	return &accountedConn{c, p.accounting, category}
}
func (p *Pool) MeteredPublicDial(category string) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		c, e := PublicDial(ctx, network, address)
		if e == nil {
			c = p.accountConn(ctx, c, category)
		}
		return c, e
	}
}
