package storage

import (
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
)

type LogRow struct {
	ID, Time      int64
	Kind, Payload string
}
type LogFilter struct {
	Kind, Query, Client, Status string
	Before, After, Until        int64
	Limit                       int
}

func logText(s string) string { return "CAST(X'" + hex.EncodeToString([]byte(s)) + "' AS TEXT)" }
func (d *DB) logExec(q string) error {
	if rc := d.exec(d.h, q, 0, 0, 0); rc != 0 {
		return fmt.Errorf("log storage: sqlite %d", rc)
	}
	return nil
}
func (d *DB) InitLogs() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.logExec("CREATE TABLE IF NOT EXISTS logs(id INTEGER PRIMARY KEY AUTOINCREMENT, ts INTEGER NOT NULL, kind TEXT NOT NULL, payload TEXT NOT NULL); CREATE INDEX IF NOT EXISTS logs_kind_id ON logs(kind,id); CREATE INDEX IF NOT EXISTS logs_ts ON logs(ts); PRAGMA journal_size_limit=1048576;")
}
func (d *DB) AppendLogs(rows []LogRow) error {
	if len(rows) == 0 {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.logExec("BEGIN IMMEDIATE"); err != nil {
		return err
	}
	defer d.logExec("ROLLBACK")
	var b strings.Builder
	b.WriteString("INSERT INTO logs(ts,kind,payload) VALUES")
	for i, r := range rows {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "(%d,%s,%s)", r.Time, logText(r.Kind), logText(r.Payload))
	}
	if err := d.logExec(b.String()); err != nil {
		return err
	}
	return d.logExec("COMMIT")
}
func (d *DB) ReadLogs(f LogFilter) ([]LogRow, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	q := "SELECT id,ts,kind,payload FROM logs WHERE kind=" + logText(f.Kind)
	if f.Before > 0 {
		q += " AND id<" + strconv.FormatInt(f.Before, 10)
	}
	if f.After > 0 {
		q += " AND ts>=" + strconv.FormatInt(f.After, 10)
	}
	if f.Until > 0 {
		q += " AND ts<" + strconv.FormatInt(f.Until, 10)
	}
	if f.Query != "" {
		q += " AND instr(lower(payload),lower(" + logText(f.Query) + "))>0"
	}
	if f.Client != "" {
		q += " AND json_extract(payload,'$.client')=" + logText(f.Client)
	}
	if f.Status != "" {
		q += " AND json_extract(payload,'$.status')=" + logText(f.Status)
	}
	q += " ORDER BY id DESC LIMIT " + strconv.Itoa(min(1001, max(1, f.Limit)))
	var stmt uintptr
	if rc := d.prepare(d.h, q, -1, &stmt, 0); rc != 0 {
		return nil, fmt.Errorf("log query: sqlite %d", rc)
	}
	defer d.finish(stmt)
	rows := make([]LogRow, 0)
	for {
		switch rc := d.step(stmt); rc {
		case 101:
			return rows, nil
		case 100:
			id, _ := strconv.ParseInt(d.column(stmt, 0), 10, 64)
			ts, _ := strconv.ParseInt(d.column(stmt, 1), 10, 64)
			rows = append(rows, LogRow{id, ts, d.column(stmt, 2), d.column(stmt, 3)})
		default:
			return nil, fmt.Errorf("log query: sqlite %d", rc)
		}
	}
}
func (d *DB) PruneLogs(traffic, system, audit, bytes int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.logExec(fmt.Sprintf("DELETE FROM logs WHERE (kind='traffic' AND ts<%d) OR (kind='system' AND ts<%d) OR (kind='audit' AND ts<%d)", traffic, system, audit)); err != nil {
		return err
	}
	return d.logExec(fmt.Sprintf("DELETE FROM logs WHERE id IN (SELECT id FROM (SELECT id,sum(length(CAST(payload AS BLOB))+128) OVER (ORDER BY id DESC ROWS UNBOUNDED PRECEDING) AS used FROM logs) WHERE used>%d)", bytes))
}
func (d *DB) ClearLogs(kind string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.logExec("DELETE FROM logs WHERE kind=" + logText(kind))
}
func (d *DB) CompactLogs() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.logExec("PRAGMA wal_checkpoint(TRUNCATE); VACUUM; PRAGMA wal_checkpoint(TRUNCATE);")
}
