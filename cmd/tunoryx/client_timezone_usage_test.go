package main

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
	"tunoryx/internal/timebucket"
)

func TestClientTimezoneQuotaHistoryAndSwitch(t *testing.T) {
	dir := t.TempDir()
	m, e := newClientManager(dir)
	if e != nil {
		t.Fatal(e)
	}
	m.timezone, e = newTimezoneSettings(dir)
	if e != nil {
		t.Fatal(e)
	}
	if e = m.timezone.set("Asia/Tehran"); e != nil {
		t.Fatal(e)
	}
	r := m.record("192.168.1.1")
	r.Policy.DailyMiB = 1
	now := time.Date(2026, 12, 1, 22, 0, 0, 0, time.UTC)
	for i, v := range []int{1048576, 100} {
		stamp := now.Add(-2*time.Hour + time.Duration(i)*30*time.Minute)
		r.Hours[stamp.Format(timebucket.HourKey)] = addClientBytes(r.Hours[stamp.Format(timebucket.HourKey)], v, true)
		r.Days[stamp.Format(timebucket.DayKey)] = addClientBytes(r.Days[stamp.Format(timebucket.DayKey)], v, true)
		r.Quarters[timebucket.Quarter(stamp)] = addClientBytes(r.Quarters[timebucket.Quarter(stamp)], v, true)
		r.trafficCounter = addClientBytes(r.trafficCounter, v, true)
	}
	d, month, approx := r.usageEstimate(now.In(m.timezone.location()))
	if d.Downloaded != 100 || month.Downloaded != 1048676 || approx || m.remaining(r, r.Policy, now) != 1048476 {
		t.Fatal(d, month, approx, m.remaining(r, r.Policy, now))
	}
	h := r.history(now.In(m.timezone.location()))
	if len(h.Hours) != 24 || len(h.Days) != 30 || h.Hours[22].Time != "2026-12-02T00:00:00+03:30" || h.Hours[22].Downloaded != 100 || h.Days[29].Downloaded != 100 || h.Estimated {
		t.Fatal(h)
	}
	if e = m.timezone.set("UTC"); e != nil {
		t.Fatal(e)
	}
	if m.remaining(r, r.Policy, now) != 0 {
		t.Fatal("UTC quota did not change")
	}
	if e = m.timezone.set("Asia/Tehran"); e != nil {
		t.Fatal(e)
	}
	if m.remaining(r, r.Policy, now) != 1048476 || r.Downloaded != 1048676 {
		t.Fatal("time zone switch lost usage")
	}
	if e = m.flush(); e != nil {
		t.Fatal(e)
	}
	restored, e := newClientManager(dir)
	if e != nil {
		t.Fatal(e)
	}
	restored.timezone, e = newTimezoneSettings(dir)
	if e != nil {
		t.Fatal(e)
	}
	rr := restored.disk.Clients[r.IP]
	if restored.remaining(rr, rr.Policy, now) != 1048476 || rr.Downloaded != r.Downloaded {
		t.Fatal(rr)
	}
}
func TestClientTimezoneHistoryAPIAndReset(t *testing.T) {
	c := testCustomization(t)
	if e := c.timezone.set("Asia/Tehran"); e != nil {
		t.Fatal(e)
	}
	m := c.clients
	session, e := m.begin(context.Background(), "192.168.1.55")
	if e != nil {
		t.Fatal(e)
	}
	session.account(session.reserve(11), 11, true)
	session.finish()
	mux := http.NewServeMux()
	c.routes(mux)
	w := configRequest(t, mux, "GET", "/api/clients/192.168.1.55", nil)
	var data struct {
		Client   clientSummary       `json:"client"`
		History  clientHistoryReport `json:"history"`
		TimeZone string              `json:"timeZone"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil || data.TimeZone != "Asia/Tehran" || data.Client.Today.Downloaded != 11 || len(data.History.Hours) != 24 || data.History.Hours[23].Downloaded != 11 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = configRequest(t, mux, "POST", "/api/clients/192.168.1.55/reset", nil)
	if w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.disk.Clients["192.168.1.55"].Quarters) != 0 {
		t.Fatal("fine buckets not cleared")
	}
}
