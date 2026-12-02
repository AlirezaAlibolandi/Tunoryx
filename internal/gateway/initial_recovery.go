package gateway

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

type autoAttemptsKey struct{}
type autoAttempts struct{ tried map[*entry]bool }

type upstreamAttempt struct {
	raw, conn net.Conn
	idle      *idleConn
	release   func()
	stop      func() bool
	once      sync.Once
}

func (s Server) wrapAttempt(ctx context.Context, raw net.Conn, release func(), user string, idle time.Duration, activity *idleActivity) *upstreamAttempt {
	raw.SetDeadline(time.Time{})
	wrapper := &idleConn{Conn: raw, timeout: idle, activity: activity, firstResponse: 20 * time.Second}
	a := &upstreamAttempt{raw: raw, conn: wrapper, idle: wrapper, release: release}
	a.stop = context.AfterFunc(ctx, func() { raw.Close() })
	if s.Wrap != nil {
		a.conn = s.Wrap(ctx, wrapper, user)
	}
	return a
}
func (a *upstreamAttempt) close() {
	if a == nil {
		return
	}
	a.once.Do(func() { a.stop(); a.conn.Close(); a.raw.Close(); a.release() })
}

func isTLSPort(target string) bool {
	_, port, err := net.SplitHostPort(target)
	return err == nil && (port == "443" || port == "8443")
}

func initialClientHello(c net.Conn, r *bufio.Reader) []byte {
	c.SetReadDeadline(time.Now().Add(350 * time.Millisecond))
	defer c.SetReadDeadline(time.Time{})
	head, err := r.Peek(5)
	if err != nil || head[0] != 22 || head[1] != 3 || head[2] > 3 || head[2] == 0 {
		return nil
	}
	length := int(binary.BigEndian.Uint16(head[3:5]))
	if length < 42 || length > 16384 {
		return nil
	}
	b, err := r.Peek(5 + length)
	if err != nil || b[5] != 1 {
		return nil
	}
	size := int(b[6])<<16 | int(b[7])<<8 | int(b[8])
	if size != length-4 || b[9] != 3 || b[10] > 3 {
		return nil
	}
	pos := 9 + 2 + 32
	if pos >= len(b) {
		return nil
	}
	session := int(b[pos])
	pos++
	if session > 32 || pos+session+2 > len(b) {
		return nil
	}
	pos += session
	ciphers := int(binary.BigEndian.Uint16(b[pos : pos+2]))
	pos += 2
	if ciphers < 2 || ciphers%2 != 0 || pos+ciphers >= len(b) {
		return nil
	}
	pos += ciphers
	compression := int(b[pos])
	pos++
	if compression == 0 || pos+compression > len(b) {
		return nil
	}
	pos += compression
	if pos < len(b) {
		if pos+2 > len(b) {
			return nil
		}
		extensions := int(binary.BigEndian.Uint16(b[pos : pos+2]))
		pos += 2
		if pos+extensions != len(b) {
			return nil
		}
		for pos < len(b) {
			if pos+4 > len(b) {
				return nil
			}
			typ := binary.BigEndian.Uint16(b[pos : pos+2])
			size := int(binary.BigEndian.Uint16(b[pos+2 : pos+4]))
			pos += 4
			if pos+size > len(b) || typ == 42 {
				return nil
			}
			pos += size
		}
	}
	hello := append([]byte(nil), b...)
	if _, err := r.Discard(len(hello)); err != nil {
		return nil
	}
	return hello
}

func (s Server) recoverInitialTLS(ctx context.Context, client net.Conn, reader *bufio.Reader, a *upstreamAttempt, user, target string, idle time.Duration, activity *idleActivity, deadline time.Time) (*upstreamAttempt, []byte, error) {
	hello := initialClientHello(client, reader)
	if len(hello) == 0 {
		return a, nil, nil
	}
	response := make([]byte, 4096)
	for {
		tracked, ok := a.raw.(*trackedConn)
		if !ok || tracked.autoRoute.Family == "" {
			return a, nil, errors.New("route changed during initial recovery")
		}
		tracked.initialTLS = true
		timeout := tracked.initialWait
		if timeout <= 0 {
			timeout = 5 * time.Second
		}
		a.idle.initialDeadline = minTime(deadline, time.Now().Add(timeout))
		n, err := a.conn.Write(hello)
		if err == nil && n != len(hello) {
			err = io.ErrShortWrite
		}
		if err == nil {
			n, err = a.conn.Read(response)
			if n > 0 {
				a.idle.initialDeadline = time.Time{}
				a.raw.SetDeadline(time.Time{})
				activity.touch()
				return a, response[:n], err
			}
		}
		if ctx.Err() != nil || tracked.closed.Load() || tracked.down.Load() > 0 || tracked.firstWrite.Load() == 0 {
			return a, nil, errors.New("initial connection stopped")
		}
		if !tracked.failureReported.Load() && tracked.lastTimeout.Load() {
			tracked.reportFailure(errFirstResponse)
		}
		if !tracked.failureReported.Load() {
			return a, nil, errors.New("initial connection unavailable")
		}
		a.close()
		if !time.Now().Before(deadline) {
			return a, nil, errors.New("initial recovery timed out")
		}
		dialCtx, cancel := context.WithDeadline(ctx, deadline)
		raw, release, err := s.Dial(dialCtx, target)
		cancel()
		if err != nil {
			return a, nil, err
		}
		a = s.wrapAttempt(ctx, raw, release, user, idle, activity)
	}
}
