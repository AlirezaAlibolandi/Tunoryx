package logging

import (
	"testing"
	"time"
	"tunoryx/internal/storage"
)

func TestTrafficDisabledByDefault(t *testing.T) {
	m, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	m.Emit(Event{Kind: "traffic", Destination: "example.com:443"})
	m.Emit(Event{Kind: "audit", Message: "PATCH /api/settings/logs"})
	deadline := time.Now().Add(5 * time.Second)
	for m.Revision() < 2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	rows, err := m.List(storage.LogFilter{Kind: "traffic", Limit: 50})
	if err != nil || len(rows) != 0 {
		t.Fatalf("traffic: %v %v", rows, err)
	}
	rows, err = m.List(storage.LogFilter{Kind: "audit", Limit: 50})
	if err != nil || len(rows) != 1 {
		t.Fatalf("audit: %v %v", rows, err)
	}
}
