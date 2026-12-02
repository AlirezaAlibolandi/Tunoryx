package gateway

import (
	"errors"
	"net"
	"sync/atomic"
	"time"
)

var errFirstResponse = errors.New("upstream first response timed out")

type idleActivity struct {
	last  atomic.Int64
	start time.Time
}

func newIdleActivity() *idleActivity { return &idleActivity{start: time.Now()} }
func (a *idleActivity) touch()       { a.last.Store(int64(time.Since(a.start))) }
func (a *idleActivity) elapsed() time.Duration {
	return time.Since(a.start) - time.Duration(a.last.Load())
}

type idleConn struct {
	net.Conn
	timeout         time.Duration
	activity        *idleActivity
	firstResponse   time.Duration
	initialDeadline time.Time
}

func (c idleConn) Read(b []byte) (int, error) {
	if !c.initialDeadline.IsZero() {
		c.Conn.SetReadDeadline(c.initialDeadline)
		return c.Conn.Read(b)
	}
	for {
		window := c.timeout
		tracked, _ := c.Conn.(*trackedConn)
		if tracked != nil && c.firstResponse > 0 && tracked.down.Load() == 0 {
			window = min(window, c.firstResponse)
		}
		c.Conn.SetReadDeadline(time.Now().Add(window))
		n, e := c.Conn.Read(b)
		if n > 0 && c.activity != nil {
			c.activity.touch()
		}
		if n == 0 && e != nil && c.activity != nil {
			if ne, ok := e.(net.Error); ok && ne.Timeout() {
				if tracked != nil && c.firstResponse > 0 && tracked.firstResponseExpired(c.firstResponse) {
					tracked.reportFailure(errFirstResponse)
					return n, e
				}
				if c.activity.elapsed() < c.timeout {
					continue
				}
			}
		}
		return n, e
	}
}
func (c idleConn) Write(b []byte) (int, error) {
	if !c.initialDeadline.IsZero() {
		c.Conn.SetWriteDeadline(c.initialDeadline)
	} else {
		c.Conn.SetWriteDeadline(time.Now().Add(c.timeout))
	}
	n, e := c.Conn.Write(b)
	if n > 0 && c.activity != nil {
		c.activity.touch()
	}
	return n, e
}
func (c idleConn) CloseWrite() error {
	if h, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return h.CloseWrite()
	}
	return nil
}
