package main

import (
	"bytes"
	"strings"
	"testing"

	"tunoryx/internal/gateway"
)

func TestPortalStats(t *testing.T) {
	s := clientSummary{
		trafficCounter: trafficCounter{Downloaded: 8 * 1048576, Uploaded: 2 * 1048576},
		Today:          trafficCounter{Downloaded: 1048576, Uploaded: 1048576},
		Month:          trafficCounter{Downloaded: 4 * 1048576, Uploaded: 1048576},
		Effective:      clientPolicy{MonthlyMiB: 10},
		DownloadRate:   1250000, UploadRate: 250000, Active: 3,
	}
	v := portalStatsFor(s)
	if v.DownMbps != 10 || v.UpMbps != 2 || v.Today != 2*1048576 || v.Total != 10*1048576 || v.Active != 3 {
		t.Fatalf("unexpected stats: %+v", v)
	}
	if v.MonthlyLimit != 10*1048576 || v.MonthlyRemaining != 5*1048576 || v.MonthlyPercent != 50 {
		t.Fatalf("unexpected quota: %+v", v)
	}
	s.Effective.MonthlyMiB = 1
	v = portalStatsFor(s)
	if v.MonthlyRemaining != 0 || v.MonthlyPercent != 100 {
		t.Fatalf("exhausted quota: %+v", v)
	}
	s.Effective.MonthlyMiB = 0
	v = portalStatsFor(s)
	if v.MonthlyLimit != 0 || v.MonthlyPercent != 0 || v.MonthlyRemaining != 0 {
		t.Fatalf("unlimited quota: %+v", v)
	}
}

func TestPortalExitOverview(t *testing.T) {
	v := usageLive{Known: true, Route: "node:abcdefghijklm", Exits: []gateway.ClientExitView{{IP: "192.0.2.1", Count: 1}, {IP: "192.0.2.2", Count: 4}}}
	if v.MainExit().IP != "192.0.2.2" || v.TunnelCount() != 5 || v.RouteLabel() != "کانفیگ · abcdefghij" {
		t.Fatalf("unexpected exit overview: %+v", v)
	}
	v = usageLive{}
	if v.MainExit() != nil || v.TunnelCount() != 0 || v.RouteLabel() != "تأیید نشده" {
		t.Fatalf("unexpected empty overview: %+v", v)
	}
}

func TestPortalTemplate(t *testing.T) {
	page := usagePage{clientSummary: clientSummary{IP: "192.0.2.10", trafficCounter: trafficCounter{Downloaded: 987654321}}, NeedsAuth: true, Listener: "primary"}
	var body bytes.Buffer
	if err := personalPage.Execute(&body, page); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(body.String(), clientVolume(page.Downloaded)) || !strings.Contains(body.String(), `data-known="false"`) {
		t.Fatal("unauthenticated page exposed traffic")
	}
	for _, id := range []string{`id="home"`, `id="route-settings"`, `id="usage"`, `id="account"`} {
		if !strings.Contains(body.String(), id) {
			t.Fatalf("missing section %s", id)
		}
	}
	page.Live = usageLive{Known: true, Stats: portalStatsFor(page.clientSummary), Exits: []gateway.ClientExitView{{IP: "203.0.113.8", Count: 2}}}
	page.Proxy = true
	body.Reset()
	if err := personalPage.Execute(&body, page); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body.String(), "203.0.113.8") || !strings.Contains(body.String(), `<style>`) || strings.Contains(body.String(), `<script`) || !strings.Contains(body.String(), clientVolume(page.Downloaded)) {
		t.Fatal("proxy page failed to render its inline layout and statistics")
	}
}

func TestAdaptiveTrafficUnits(t *testing.T) {
	for _, tc := range []struct {
		value int64
		want  string
	}{{0, "0 B"}, {512, "512 B"}, {1024, "1 KiB"}, {1572864, "1.5 MiB"}, {1073741824, "1 GiB"}, {1099511627776, "1 TiB"}} {
		if got := clientVolume(tc.value); got != tc.want {
			t.Fatalf("%d: %s != %s", tc.value, got, tc.want)
		}
	}
	if got := clientSpeed(8.388608); got != "1 MiB/s" {
		t.Fatal(got)
	}
	if got := clientSpeed(0.004096); got != "512 B/s" {
		t.Fatal(got)
	}
}
