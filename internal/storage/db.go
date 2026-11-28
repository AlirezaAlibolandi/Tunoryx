package storage

import (
	"encoding/hex"
	"fmt"
	"github.com/ebitengine/purego"
	"sync"
)

type DB struct {
	mu      sync.Mutex
	h       uintptr
	exec    func(uintptr, string, uintptr, uintptr, uintptr) int32
	prepare func(uintptr, string, int32, *uintptr, uintptr) int32
	step    func(uintptr) int32
	column  func(uintptr, int32) string
	finish  func(uintptr) int32
	close   func(uintptr) int32
}

func Open(path string) (*DB, error) {
	lib, err := library()
	if err != nil {
		return nil, err
	}
	d := new(DB)
	var open func(string, *uintptr) int32
	for name, fn := range map[string]any{"open": &open, "exec": &d.exec, "prepare_v2": &d.prepare, "step": &d.step, "column_text": &d.column, "finalize": &d.finish, "close": &d.close} {
		purego.RegisterLibFunc(fn, lib, "sqlite3_"+name)
	}
	if rc := open(path, &d.h); rc != 0 {
		return nil, fmt.Errorf("sqlite open: %d", rc)
	}
	if rc := d.exec(d.h, "PRAGMA journal_mode=WAL;PRAGMA busy_timeout=5000;CREATE TABLE IF NOT EXISTS nodes(id TEXT PRIMARY KEY, config TEXT NOT NULL);", 0, 0, 0); rc != 0 {
		d.Close()
		return nil, fmt.Errorf("sqlite migration: %d", rc)
	}
	return d, nil
}
func (d *DB) Close() { d.close(d.h) }
func (d *DB) PutBatch(rows map[string]string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if rc := d.exec(d.h, "BEGIN IMMEDIATE", 0, 0, 0); rc != 0 {
		return fmt.Errorf("sqlite begin: %d", rc)
	}
	defer d.exec(d.h, "ROLLBACK", 0, 0, 0)
	for id, config := range rows {
		q := "INSERT OR IGNORE INTO nodes VALUES(CAST(X'" + hex.EncodeToString([]byte(id)) + "' AS TEXT),CAST(X'" + hex.EncodeToString([]byte(config)) + "' AS TEXT))"
		if rc := d.exec(d.h, q, 0, 0, 0); rc != 0 {
			return fmt.Errorf("sqlite insert: %d", rc)
		}
	}
	if rc := d.exec(d.h, "COMMIT", 0, 0, 0); rc != 0 {
		return fmt.Errorf("sqlite commit: %d", rc)
	}
	return nil
}
func (d *DB) Load() (map[string]string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var stmt uintptr
	if rc := d.prepare(d.h, "SELECT id,config FROM nodes", -1, &stmt, 0); rc != 0 {
		return nil, fmt.Errorf("sqlite select: %d", rc)
	}
	defer d.finish(stmt)
	out := map[string]string{}
	for {
		rc := d.step(stmt)
		if rc == 101 {
			return out, nil
		}
		if rc != 100 {
			return nil, fmt.Errorf("sqlite step: %d", rc)
		}
		out[d.column(stmt, 0)] = d.column(stmt, 1)
	}
}
