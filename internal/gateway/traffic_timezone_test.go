package gateway

import (
	"os"
	"path/filepath"
	"testing"
	"time"
	_ "time/tzdata"
)

func TestTrafficTimezonePeriodsAndBudget(t *testing.T) {
	l, e := OpenTrafficLedger(filepath.Join(t.TempDir(), "traffic.json"))
	if e != nil {
		t.Fatal(e)
	}
	loc, e := time.LoadLocation("Asia/Tehran")
	if e != nil {
		t.Fatal(e)
	}
	l.SetLocation(func() *time.Location { return loc })
	now := time.Date(2026, 12, 1, 22, 0, 0, 0, time.UTC)
	l.add(now.Add(-2*time.Hour), "client_proxy", 100, 20)
	l.add(now.Add(-90*time.Minute), "client_proxy", 200, 40)
	l.add(now.Add(-105*time.Minute), "health_check", 1048576, 0)
	l.add(now.Add(-60*time.Minute), "health_check", 33, 7)
	r, e := l.report(now, "today", "", "", 1)
	if e != nil || r.TimeZone != "Asia/Tehran" || r.LocalDate != "2026-12-02" || r.Buckets[0].Time != "2026-12-02T00:00:00+03:30" || len(r.Buckets) != 2 || r.Categories["client_proxy"].total() != 240 || r.TodayTests != 40 || r.Estimated {
		t.Fatal(r, e)
	}
	yesterday, e := l.report(now, "custom", "2026-12-01", "2026-12-01", 1)
	if e != nil || yesterday.Categories["client_proxy"].total() != 120 || yesterday.Categories["health_check"].total() != 1048576 {
		t.Fatal(yesterday, e)
	}
	month, e := l.report(now, "month", "", "", 1)
	if e != nil || len(month.Buckets) != 2 || month.Categories["client_proxy"].total() != 360 {
		t.Fatal(month, e)
	}
	all, e := l.report(now, "all", "", "", 1)
	if e != nil || all.Categories["client_proxy"].total() != 360 {
		t.Fatal(all, e)
	}
	loc = time.UTC
	utc, e := l.report(now, "today", "", "", 1)
	if e != nil || utc.Categories["client_proxy"].total() != 360 || utc.TodayTests != 1048616 || utc.Estimated {
		t.Fatal(utc, e)
	}
}
func TestTrafficTimezoneRepeatedHourAndPersistence(t *testing.T) {
	loc, e := time.LoadLocation("Europe/Berlin")
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(t.TempDir(), "traffic.json")
	l, e := OpenTrafficLedger(path)
	if e != nil {
		t.Fatal(e)
	}
	l.SetLocation(func() *time.Location { return loc })
	now := time.Date(2026, 10, 25, 22, 55, 0, 0, time.UTC)
	l.add(time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC), "client_proxy", 11, 0)
	l.add(time.Date(2026, 10, 25, 1, 30, 0, 0, time.UTC), "client_proxy", 22, 0)
	r, e := l.report(now, "today", "", "", 0)
	if e != nil || len(r.Buckets) != 25 || r.Buckets[2].Time != "2026-10-25T02:00:00+02:00" || r.Buckets[3].Time != "2026-10-25T02:00:00+01:00" || r.Buckets[2].Categories["client_proxy"].Downloaded != 11 || r.Buckets[3].Categories["client_proxy"].Downloaded != 22 {
		t.Fatal(r, e)
	}
	l.add(time.Now(), "client_proxy", 33, 0)
	if e = l.Flush(); e != nil {
		t.Fatal(e)
	}
	restored, e := OpenTrafficLedger(path)
	if e != nil {
		t.Fatal(e)
	}
	if len(restored.data.Quarters) == 0 || restored.data.Total["client_proxy"].Downloaded != 66 {
		t.Fatal(restored.data)
	}
}

func TestTrafficTimezoneLegacyLedgerUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "traffic.json")
	legacy := `{"started":"2026-12-01T20:00:00Z","total":{"client_proxy":{"downloaded":101,"uploaded":61}},"hours":{"2026-12-01T20":{"client_proxy":{"downloaded":101,"uploaded":61}}},"days":{"2026-12-01":{"client_proxy":{"downloaded":101,"uploaded":61}}}}`
	if e := os.WriteFile(path, []byte(legacy), 0600); e != nil {
		t.Fatal(e)
	}
	l, e := OpenTrafficLedger(path)
	if e != nil {
		t.Fatal(e)
	}
	loc, e := time.LoadLocation("Asia/Tehran")
	if e != nil {
		t.Fatal(e)
	}
	l.SetLocation(func() *time.Location { return loc })
	now := time.Date(2026, 12, 1, 22, 0, 0, 0, time.UTC)
	l.add(now.Add(-90*time.Minute), "client_proxy", 7, 3)
	r, e := l.report(now, "today", "", "", 0)
	if e != nil || !r.Estimated || r.Categories["client_proxy"] != (TrafficBytes{58, 34}) {
		t.Fatal(r, e)
	}
	prev, e := l.report(now, "custom", "2026-12-01", "2026-12-01", 0)
	if e != nil || !prev.Estimated || prev.Categories["client_proxy"] != (TrafficBytes{50, 30}) {
		t.Fatal(prev, e)
	}
	all, e := l.report(now, "all", "", "", 0)
	if e != nil || all.Categories["client_proxy"] != (TrafficBytes{108, 64}) {
		t.Fatal(all, e)
	}
}
