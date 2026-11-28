package gateway

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/netip"
	"time"
)

type leaseKey struct{}
type Lease struct {
	ID      string
	IP      netip.Addr
	Expires time.Time
}

func (p *Pool) expireLocked() {
	for id, l := range p.leases {
		if time.Now().After(l.Expires) {
			delete(p.leases, id)
			delete(p.claims, l.IP)
		}
	}
}
func (p *Pool) LeaseAPI(w http.ResponseWriter, r *http.Request) {
	var input leaseInput
	if r.Method == "POST" || r.Method == "PATCH" {
		var e error
		input, e = decodeLease(w, r)
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expireLocked()
	w.Header().Set("Content-Type", "application/json")
	id := r.PathValue("id")
	switch r.Method {
	case "POST":
		if p.leases == nil {
			p.leases = map[string]Lease{}
			p.claims = map[netip.Addr]string{}
		}
		ip := p.leaseCandidateLocked(input.IP)
		if !ip.IsValid() {
			http.Error(w, "no verified exit", 503)
			return
		}
		delete(p.busy, ip)
		var b [16]byte
		rand.Read(b[:])
		id = hex.EncodeToString(b[:])
		l := Lease{id, ip, time.Now().Add(time.Duration(input.TTLSeconds) * time.Second)}
		p.leases[id] = l
		p.claims[ip] = id
		json.NewEncoder(w).Encode(l)
	case "GET":
		json.NewEncoder(w).Encode(p.leases)
	default:
		l, ok := p.leases[id]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if r.Method == "DELETE" {
			delete(p.leases, id)
			delete(p.claims, l.IP)
			w.WriteHeader(204)
			return
		}
		l.Expires = time.Now().Add(time.Duration(input.TTLSeconds) * time.Second)
		p.leases[id] = l
		json.NewEncoder(w).Encode(l)
	}
}
