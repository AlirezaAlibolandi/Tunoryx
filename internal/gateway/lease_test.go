package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func TestLeaseIsolation(t *testing.T) {
	ip := netip.MustParseAddr("1.1.1.1")
	p := &Pool{nodes: map[string]*entry{"a": {ip: ip, verified: time.Now()}}, busy: map[netip.Addr]bool{}}
	w := httptest.NewRecorder()
	p.LeaseAPI(w, httptest.NewRequest("POST", "/api/leases", nil))
	var l Lease
	if e := json.Unmarshal(w.Body.Bytes(), &l); e != nil || l.IP != ip {
		t.Fatal(l, e)
	}
	if n, _ := p.reserve(); n != nil {
		t.Fatal("reserved exit available to others")
	}
	p.mu.Lock()
	n, _ := p.selectLocked(l.ID)
	p.mu.Unlock()
	if n == nil {
		t.Fatal("lease unavailable")
	}
	r := httptest.NewRequest("DELETE", "/api/leases/"+l.ID, nil)
	r.SetPathValue("id", l.ID)
	p.LeaseAPI(httptest.NewRecorder(), r)
	if n, _ := p.reserve(); n != nil {
		t.Fatal("active exit reused")
	}
}
func BenchmarkPoolReserve(b *testing.B) {
	p := &Pool{nodes: map[string]*entry{}, busy: map[netip.Addr]bool{}}
	for i := range 200 {
		a := netip.AddrFrom4([4]byte{1, 1, 1, byte(i)})
		p.nodes[a.String()] = &entry{ip: a, verified: time.Now()}
	}
	b.ReportAllocs()
	for b.Loop() {
		_, ip := p.reserve()
		delete(p.busy, ip)
	}
}
