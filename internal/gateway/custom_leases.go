package gateway

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
)

type leaseInput struct {
	IP         string
	TTLSeconds int
}

func decodeLease(w http.ResponseWriter, r *http.Request) (leaseInput, error) {
	v := leaseInput{TTLSeconds: 600}
	if r.Body != nil {
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		d.DisallowUnknownFields()
		e := d.Decode(&v)
		if e != nil && e != io.EOF {
			return v, e
		}
		if e == nil && d.Decode(new(any)) != io.EOF {
			return v, errors.New("invalid body")
		}
	}
	if v.TTLSeconds < 30 || v.TTLSeconds > 86400 {
		return v, errors.New("TTL must be 30–86400 seconds")
	}
	return v, nil
}
func (p *Pool) leaseCandidateLocked(ip string) netip.Addr {
	if ip == "" {
		_, a := p.selectLocked("")
		if a.IsValid() {
			delete(p.busy, a)
		}
		return a
	}
	a, e := netip.ParseAddr(ip)
	if e != nil {
		return netip.Addr{}
	}
	a = a.Unmap()
	if p.busy[a] || p.claims[a] != "" {
		return netip.Addr{}
	}
	for _, n := range p.nodes {
		if n.ip == a && n.restoredUntil.IsZero() && p.freshLocked(n) {
			return a
		}
	}
	return netip.Addr{}
}
