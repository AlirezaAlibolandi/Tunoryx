package gateway

import (
	"context"
	"net"
	"net/netip"
	"path/filepath"
	"testing"
	"time"
	"tunoryx/internal/feed"
)

func TestExitCountryRequiresMatchingIP(t *testing.T) {
	for _, tc := range []struct{ ip, body, want string }{
		{"8.8.8.8", "ip=8.8.8.8\ncolo=FRA\nloc=US\n", "US"},
		{"8.8.8.8", "ip=1.1.1.1\nloc=DE\n", ""},
		{"8.8.8.8", "ip=8.8.8.8\nloc=XX\n", ""},
		{"8.8.8.8", "ip=8.8.8.8\nloc=T1\n", ""},
		{"8.8.8.8", "ip=8.8.8.8\ncolo=FRA\n", ""},
		{"8.8.8.8", "ip=8.8.8.8\nloc=US\nloc=DE\n", ""},
		{"2001:4860:4860::8888", "ip=2001:4860:4860:0:0:0:0:8888\nloc=NL\n", "NL"},
		{"8.8.8.8", "ip=::ffff:8.8.8.8\nloc=IR\n", "IR"},
	} {
		if got := parseExitCountry(tc.body, netip.MustParseAddr(tc.ip)); got != tc.want {
			t.Fatalf("%q got %q want %q", tc.body, got, tc.want)
		}
	}
}

func TestCountryCacheAndCheckpoint(t *testing.T) {
	p, a, _ := failoverPool()
	a.node.Country = "DE"
	if nodeRegion(a) != "unknown" {
		t.Fatal("unverified name used")
	}
	now := time.Now()
	a.country = exitCountry{Code: "NL", Checked: now}
	p.countries.entries = map[netip.Addr]exitCountry{a.ip: a.country}
	p.engine = dialFunc(func(context.Context, feed.Node, string, string) (net.Conn, error) {
		t.Fatal("cached location dialed again")
		return nil, nil
	})
	if v := p.lookupExitCountry(context.Background(), a.node, a.ip); v.Code != "NL" {
		t.Fatal(v)
	}
	p.checkpointPath = filepath.Join(t.TempDir(), "health.json")
	if err := p.saveHealth(); err != nil {
		t.Fatal(err)
	}
	q, c, _ := failoverPool()
	if err := q.RestoreHealth(p.checkpointPath); err != nil {
		t.Fatal(err)
	}
	if nodeRegion(c) != "NL" {
		t.Fatal("country not restored")
	}
	c.country.Checked = now.Add(-countryTTL)
	if nodeRegion(c) != "unknown" {
		t.Fatal("stale country used")
	}
	c.country = exitCountry{Code: "NL", Checked: now}
	c.ip = netip.Addr{}
	if nodeRegion(c) != "unknown" {
		t.Fatal("country without verified IP")
	}
}
