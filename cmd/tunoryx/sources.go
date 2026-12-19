package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"tunoryx/internal/gateway"
)

type source struct {
	membership                     map[string]bool
	Host, ID, State, Message, Name string
	Configured                     bool
	Disabled                       bool
	Updated                        time.Time
	Added, Unsupported             int
	Duplicates                     int
	Import                         *gateway.ImportReport `json:",omitempty"`
	LastRefresh                    time.Time
	link, etag                     string
	ids                            []string
	queued                         bool
}
type sources struct {
	mu      sync.Mutex
	items   []*source
	file    string
	pool    *gateway.Pool
	wake    chan struct{}
	client  *http.Client
	policy  func(string) sourcePolicy
	managed map[string]bool
}

func validLink(s string) bool {
	u, e := url.ParseRequestURI(s)
	return e == nil && u.Scheme == "https" && u.Hostname() != "" && u.Fragment == ""
}
func newSources(dir string, seeds []string, p *gateway.Pool) (*sources, error) {
	m := &sources{file: filepath.Join(dir, "subscriptions.json"), pool: p, wake: make(chan struct{}, 1), client: &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DialContext: p.MeteredPublicDial("subscription_fetch"), MaxIdleConns: 4, IdleConnTimeout: 30 * time.Second}, CheckRedirect: func(r *http.Request, v []*http.Request) error {
		if len(v) > 4 || r.URL.Scheme != "https" {
			return errors.New("redirect denied")
		}
		return nil
	}}}
	m.managed = map[string]bool{}
	if loaded, err := m.loadState(seeds); err != nil {
		return nil, err
	} else if loaded {
		return m, nil
	}
	var saved []string
	b, e := os.ReadFile(m.file)
	if e == nil {
		if e = json.Unmarshal(b, &saved); e != nil {
			return nil, e
		}
	} else if !os.IsNotExist(e) {
		return nil, e
	}
	for index, s := range append(seeds, saved...) {
		if !validLink(s) {
			return nil, errors.New("invalid subscription URL")
		}
		if m.add(s) && index < len(seeds) {
			m.items[len(m.items)-1].Configured = true
		}
	}
	m.restoreMetadata()
	m.syncAvailabilityLocked()
	return m, nil
}
func (m *sources) add(s string) bool {
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(s)))[:8]
	for _, i := range m.items {
		if i.link == s {
			return false
		}
		if i.ID == id {
			var b [16]byte
			if _, e := rand.Read(b[:]); e != nil {
				return false
			}
			id = hex.EncodeToString(b[:])
		}
	}
	return m.addWithID(s, id)
}
func (m *sources) addWithID(s, id string) bool {
	for _, i := range m.items {
		if i.ID == id || i.link == s {
			return false
		}
	}
	u, _ := url.Parse(s)
	m.items = append(m.items, &source{ID: id, Host: u.Host, State: "queued", link: s, queued: true, Updated: time.Now()})
	return true
}
func (m *sources) signal() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}
func (m *sources) routes(mux *http.ServeMux) {
	m.detailRoutes(mux)
	mux.HandleFunc("POST /api/sources", func(w http.ResponseWriter, r *http.Request) {
		var input struct{ URL, Name string }
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&input) != nil {
			http.Error(w, "invalid", 400)
			return
		}
		s := strings.TrimSpace(input.URL)
		if !validLink(s) {
			http.Error(w, "https required", 400)
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if !m.add(s) {
			http.Error(w, "duplicate", 409)
			return
		}
		m.items[len(m.items)-1].Name = strings.TrimSpace(input.Name)
		if len(m.items[len(m.items)-1].Name) > 120 {
			m.items = m.items[:len(m.items)-1]
			http.Error(w, "name too long", 400)
			return
		}
		if err := m.saveMetadataLocked(); err != nil {
			m.items = m.items[:len(m.items)-1]
			http.Error(w, "save failed", 500)
			return
		}
		m.signal()
		w.WriteHeader(202)
	})
	mux.HandleFunc("POST /api/sources/refresh", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		for _, i := range m.items {
			if i.Disabled {
				continue
			}
			i.queued = true
			if i.State != "fetching" && i.State != "importing" {
				i.State = "queued"
			}
		}
		m.mu.Unlock()
		m.signal()
		w.WriteHeader(202)
	})
	mux.HandleFunc("GET /api/sources", func(w http.ResponseWriter, r *http.Request) {
		type view struct {
			source
			Progress gateway.Progress
		}
		m.mu.Lock()
		snapshot := make([]source, len(m.items))
		for j, i := range m.items {
			snapshot[j] = *i
			if i.Import != nil {
				report := *i.Import
				report.Issues = nil
				snapshot[j].Import = &report
			}
		}
		m.mu.Unlock()
		out := make([]view, 0, len(snapshot))
		for _, i := range snapshot {
			out = append(out, view{i, m.pool.Progress(i.ids)})
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(out)
	})
}
func (m *sources) run(ctx context.Context) {
	timer := time.NewTicker(time.Minute)
	defer timer.Stop()
	for ctx.Err() == nil {
		var item *source
		m.mu.Lock()
		for _, i := range m.items {
			if i.queued && !i.Disabled && (item == nil || m.policyFor(i.ID).Priority > m.policyFor(item.ID).Priority) {
				item = i
			}
		}
		if item != nil {
			i := item
			i.queued = false
			i.State = "fetching"
			i.Message = ""
			i.Updated = time.Now()
		}
		m.mu.Unlock()
		if item != nil {
			m.fetch(ctx, item)
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-m.wake:
		case <-timer.C:
			m.mu.Lock()
			for _, i := range m.items {
				pol := m.policyFor(i.ID)
				if i.Disabled || !pol.AutoRefresh || time.Since(i.Updated) < time.Duration(pol.IntervalMinutes)*time.Minute {
					continue
				}
				i.queued = true
				i.State = "queued"
			}
			m.mu.Unlock()
		}
	}
}
func (m *sources) fetch(ctx context.Context, i *source) {
	finish := func(state, msg string) {
		m.mu.Lock()
		defer m.mu.Unlock()
		i.State = state
		if state == "ready" {
			i.LastRefresh = time.Now()
			if err := m.saveMetadataLocked(); err != nil {
				log.Print("subscription metadata save failed")
			}
		}
		i.Message = msg
		i.Updated = time.Now()
	}
	req, e := http.NewRequestWithContext(ctx, "GET", i.link, nil)
	if e != nil {
		finish("error", "لینک نامعتبر است")
		return
	}
	pol := m.policyFor(i.ID)
	if pol.UserAgent != "" {
		req.Header.Set("User-Agent", pol.UserAgent)
	}
	if i.Import != nil && i.etag != "" && pol.MaxConfigs == 0 && len(pol.Protocols) == 0 {
		req.Header.Set("If-None-Match", i.etag)
	}
	resp, e := m.client.Do(req)
	if e != nil {
		finish("error", "اتصال به منبع برقرار نشد")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == 304 {
		finish("ready", "اشتراک تغییری نکرده است")
		return
	}
	if resp.StatusCode != 200 {
		finish("error", fmt.Sprintf("پاسخ منبع HTTP %d", resp.StatusCode))
		return
	}
	body, e := bounded(resp.Body)
	if e != nil {
		finish("error", "خواندن اشتراک ناموفق بود")
		return
	}
	finish("importing", "")
	ids, added := map[string]bool{}, map[string]bool{}
	pol = m.policyFor(i.ID)
	m.mu.Lock()
	old := *i
	report, e := m.pool.ImportWithOwnership(body, ids, added, pol.MaxConfigs, pol.Protocols)
	for id := range added {
		m.managed[id] = true
	}
	if e != nil {
		i.State = "error"
		i.Message = "پردازش اشتراک ناموفق بود"
		i.Updated = time.Now()
		if err := m.saveMetadataLocked(); err != nil {
			log.Print("subscription metadata save failed")
			m.syncAvailabilityLocked()
		}
		m.mu.Unlock()
		return
	}
	i.Added = report.Added
	i.Unsupported = report.Unsupported
	i.Import = &report
	keys := make([]string, 0, len(ids))
	for id := range ids {
		keys = append(keys, id)
	}
	sort.Strings(keys)
	i.ids = keys
	i.membership = ids
	i.Duplicates = report.Duplicates
	i.LastRefresh = time.Now()
	i.etag = resp.Header.Get("ETag")
	i.State = "ready"
	i.Updated = time.Now()
	if err := m.saveMetadataLocked(); err != nil {
		*i = old
		i.State = "error"
		i.Message = "subscription state save failed"
		i.Updated = time.Now()
		m.syncAvailabilityLocked()
		log.Print("subscription metadata save failed")
	}
	m.mu.Unlock()
}

func (m *sources) policyFor(id string) sourcePolicy {
	if m.policy != nil {
		return m.policy(id)
	}
	return defaultSourcePolicy()
}
func (m *sources) allowedIDs(sources []string) map[string]bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]bool{}
	for _, s := range m.items {
		if s.Disabled {
			continue
		}
		for _, id := range sources {
			if s.ID == id {
				for _, key := range s.ids {
					out[key] = true
				}
				break
			}
		}
	}
	return out
}

func (m *sources) filters(ids []string, policies map[string]sourcePolicy) []gateway.SourceFilter {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []gateway.SourceFilter{}
	for _, s := range m.items {
		if s.Disabled {
			continue
		}
		for _, id := range ids {
			if id != s.ID {
				continue
			}
			p, ok := policies[id]
			if !ok {
				p = defaultSourcePolicy()
			}
			out = append(out, gateway.SourceFilter{IDs: s.membership, MaxLatencyMS: p.MaxLatencyMS, MinMbps: p.MinMbps, MinSuccess: p.MinSuccess, Protocols: p.Protocols})
			break
		}
	}
	return out
}
