package logging

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"tunoryx/internal/storage"
)

type Settings struct {
	Traffic   bool   `json:"traffic_logging"`
	System    bool   `json:"system_logging"`
	Audit     bool   `json:"audit_logging"`
	Trace     bool   `json:"routing_trace"`
	Retention int    `json:"retention_days"`
	MaxMB     int    `json:"max_storage_mb"`
	Level     string `json:"log_level"`
}

func Defaults() Settings {
	return Settings{System: true, Audit: true, Retention: 7, MaxMB: 250, Level: "INFO"}
}
func (s Settings) Valid() bool {
	return s.Retention >= 1 && s.Retention <= 90 && s.MaxMB >= 10 && s.MaxMB <= 1024 && (s.Level == "DEBUG" || s.Level == "INFO" || s.Level == "WARN" || s.Level == "ERROR")
}

type Event struct {
	epoch         uint64
	ID            int64     `json:"id,omitempty"`
	Time          time.Time `json:"time"`
	Kind          string    `json:"kind"`
	Level         string    `json:"level,omitempty"`
	Category      string    `json:"category,omitempty"`
	Message       string    `json:"message,omitempty"`
	RequestID     string    `json:"request_id,omitempty"`
	Client        string    `json:"client,omitempty"`
	Username      string    `json:"username,omitempty"`
	Listener      string    `json:"listener,omitempty"`
	Destination   string    `json:"destination,omitempty"`
	DestinationIP string    `json:"destination_ip,omitempty"`
	Inbound       string    `json:"inbound,omitempty"`
	Route         string    `json:"route,omitempty"`
	ProxyID       string    `json:"proxy_id,omitempty"`
	ExitIP        string    `json:"exit_ip,omitempty"`
	Region        string    `json:"region,omitempty"`
	Protocol      string    `json:"protocol,omitempty"`
	Service       string    `json:"service,omitempty"`
	Behavior      string    `json:"behavior,omitempty"`
	Status        string    `json:"status,omitempty"`
	TTFBMS        int64     `json:"ttfb_ms,omitempty"`
	DurationMS    int64     `json:"duration_ms,omitempty"`
	Uploaded      int64     `json:"uploaded,omitempty"`
	Downloaded    int64     `json:"downloaded,omitempty"`
	Attempts      int       `json:"attempts,omitempty"`
	HTTPStatus    int       `json:"http_status,omitempty"`
	Trace         []Attempt `json:"trace,omitempty"`
}
type Attempt struct {
	ProxyID string `json:"proxy_id,omitempty"`
	ExitIP  string `json:"exit_ip,omitempty"`
	Route   string `json:"route"`
	Status  string `json:"status"`
}
type Manager struct {
	db                        *storage.DB
	path                      string
	settings                  atomic.Pointer[Settings]
	queue, audit              chan Event
	stop, done                chan struct{}
	dropped, revision         atomic.Uint64
	mu                        sync.Mutex
	writeMu                   sync.Mutex
	trafficEpoch, systemEpoch atomic.Uint64
	closed                    atomic.Bool
}

var active atomic.Pointer[Manager]

func Open(dir string) (*Manager, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	m := &Manager{path: filepath.Join(dir, "settings.json"), queue: make(chan Event, 8192), audit: make(chan Event, 1024), stop: make(chan struct{}), done: make(chan struct{})}
	s := Defaults()
	if b, err := os.ReadFile(m.path); err == nil {
		if json.Unmarshal(b, &s) != nil || !s.Valid() {
			return nil, errors.New("invalid log settings")
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	path := filepath.Join(dir, "logs.db")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	if err = os.Chmod(path, 0600); err != nil {
		return nil, err
	}
	m.db, err = storage.Open(path)
	if err != nil {
		return nil, err
	}
	if err = m.db.InitLogs(); err != nil {
		m.db.Close()
		return nil, err
	}
	m.settings.Store(&s)
	active.Store(m)
	go m.run()
	return m, nil
}
func Current() *Manager               { return active.Load() }
func (m *Manager) Settings() Settings { return *m.settings.Load() }
func (m *Manager) Dropped() uint64    { return m.dropped.Load() }
func (m *Manager) Revision() uint64   { return m.revision.Load() }
func (m *Manager) Save(s Settings) error {
	if !s.Valid() {
		return errors.New("invalid log settings")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp := m.path + ".tmp"
	if err = os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	if err = os.Rename(tmp, m.path); err != nil {
		os.Remove(tmp)
		return err
	}
	m.settings.Store(&s)
	return nil
}
func Emit(e Event) {
	if m := Current(); m != nil {
		m.Emit(e)
	}
}
func level(v string) int {
	switch v {
	case "DEBUG":
		return 0
	case "INFO":
		return 1
	case "WARN":
		return 2
	case "ERROR":
		return 3
	}
	return -1
}
func (m *Manager) Emit(e Event) {
	if m.closed.Load() {
		return
	}
	s := m.Settings()
	switch e.Kind {
	case "traffic":
		if !s.Traffic {
			return
		}
		if !s.Trace {
			e.Trace = nil
		}
	case "audit":
		if !s.Audit {
			return
		}
	case "system":
		if !s.System || level(e.Level) < level(s.Level) {
			return
		}
	default:
		return
	}
	if e.Time.IsZero() {
		e.Time = time.Now().UTC()
	}
	if e.Kind == "traffic" {
		e.epoch = m.trafficEpoch.Load()
	} else if e.Kind == "system" {
		e.epoch = m.systemEpoch.Load()
	}
	q := m.queue
	if e.Kind == "audit" {
		q = m.audit
	}
	select {
	case q <- e:
	default:
		m.dropped.Add(1)
	}
}
func System(l, c, msg string) { Emit(Event{Kind: "system", Level: l, Category: c, Message: msg}) }

type LegacyWriter struct{ Output io.Writer }

func (w LegacyWriter) Write(p []byte) (int, error) {
	n, err := w.Output.Write(p)
	line := string(p)
	for _, x := range []struct{ prefix, level, category, message string }{
		{"health restore:", "WARN", "Health", "Saved health recovery failed"},
		{"traffic ledger save failed:", "ERROR", "Storage", "Traffic ledger save failed"},
		{"dashboard bind=", "INFO", "Network", "Dashboard and proxy listeners started"},
		{"first-run setup required", "INFO", "Authentication", "Administrator setup required"},
		{"dashboard HTTP is not encrypted", "WARN", "Network", "Dashboard HTTP is unencrypted"},
		{"subscription metadata save failed", "ERROR", "Subscription", "Subscription metadata save failed"},
		{"client statistics save failed", "ERROR", "Storage", "Client statistics save failed"},
	} {
		if strings.Contains(line, x.prefix) {
			System(x.level, x.category, x.message)
			break
		}
	}
	return n, err
}
func (m *Manager) run() {
	defer close(m.done)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	clean := time.NewTicker(time.Minute)
	defer clean.Stop()
	batch := make([]Event, 0, 256)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		m.writeMu.Lock()
		defer m.writeMu.Unlock()
		rows := make([]storage.LogRow, 0, len(batch))
		for _, e := range batch {
			if (e.Kind == "traffic" && e.epoch != m.trafficEpoch.Load()) || (e.Kind == "system" && e.epoch != m.systemEpoch.Load()) {
				continue
			}
			s := m.Settings()
			if (e.Kind == "traffic" && !s.Traffic) || (e.Kind == "system" && !s.System) || (e.Kind == "audit" && !s.Audit) {
				continue
			}
			if e.Kind == "traffic" && !s.Trace {
				e.Trace = nil
			}
			b, err := json.Marshal(e)
			if err != nil {
				m.dropped.Add(1)
				continue
			}
			rows = append(rows, storage.LogRow{Time: e.Time.UnixMilli(), Kind: e.Kind, Payload: string(b)})
		}
		if err := m.db.AppendLogs(rows); err != nil {
			m.dropped.Add(uint64(len(rows)))
		} else if len(rows) > 0 {
			m.revision.Add(1)
		}
		batch = batch[:0]
	}
	prune := func() {
		s := m.Settings()
		now := time.Now()
		if err := m.db.PruneLogs(now.AddDate(0, 0, -s.Retention).UnixMilli(), now.AddDate(0, 0, -30).UnixMilli(), now.AddDate(0, 0, -90).UnixMilli(), int64(s.MaxMB)*1024*1024*8/10); err != nil {
			m.dropped.Add(1)
			return
		}
		var total int64
		for _, suffix := range []string{"", "-wal", "-shm"} {
			if f, err := os.Stat(filepath.Join(filepath.Dir(m.path), "logs.db") + suffix); err == nil {
				total += f.Size()
			}
		}
		if total > int64(s.MaxMB)*1024*1024 {
			if err := m.db.CompactLogs(); err != nil {
				m.dropped.Add(1)
			}
		}
		m.revision.Add(1)
	}
	prune()
	for {
		select {
		case e := <-m.audit:
			batch = append(batch, e)
		case e := <-m.queue:
			batch = append(batch, e)
		case <-tick.C:
			flush()
		case <-clean.C:
			flush()
			prune()
		case <-m.stop:
			for {
				select {
				case e := <-m.audit:
					batch = append(batch, e)
				case e := <-m.queue:
					batch = append(batch, e)
				default:
					flush()
					return
				}
				if len(batch) >= 256 {
					flush()
				}
			}
		}
		if len(batch) >= 256 {
			flush()
		}
	}
}
func (m *Manager) Close() {
	if !m.closed.CompareAndSwap(false, true) {
		return
	}
	active.CompareAndSwap(m, nil)
	close(m.stop)
	<-m.done
	m.db.Close()
}
func (m *Manager) List(f storage.LogFilter) ([]Event, error) {
	rows, err := m.db.ReadLogs(f)
	if err != nil {
		return nil, err
	}
	out := make([]Event, 0, len(rows))
	for _, r := range rows {
		var e Event
		if json.Unmarshal([]byte(r.Payload), &e) == nil {
			e.ID = r.ID
			out = append(out, e)
		}
	}
	return out, nil
}
func (m *Manager) Clear(kind string) error {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	switch kind {
	case "traffic":
		m.trafficEpoch.Add(1)
	case "system":
		m.systemEpoch.Add(1)
	default:
		return errors.New("invalid log category")
	}
	if err := m.db.ClearLogs(kind); err != nil {
		return err
	}
	m.revision.Add(1)
	return nil
}
