package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"runtime/debug"
	"sync"
	"time"

	"github.com/charmbracelet/ssh"
)

// ── Guards ────────────────────────────────────────────────────────────────────
// Limits on what one client can make the server do. The SSH library accepts
// whatever the protocol allows, so sizes a visitor would never need are cut here.

const (
	// maxCommandLen bounds `ssh host <cmd>`: splitting a command into words
	// takes time quadratic in its longest word.
	maxCommandLen = 1024
	// maxInbound is how much one connection may send in its lifetime. Visitors
	// send key presses; half an hour of a held-down key is well under this.
	maxInbound = 8 << 20
	// maxCols and maxRows cap the window size a client can claim. Pages are
	// padded to the width, so a made-up one would cost real memory.
	maxCols = 1000
	maxRows = 1000
	// keysPerSec is how many bytes of key presses one connection has handled a
	// second, after a first keyBurst that covers typing ahead and pasting. Every
	// key redraws the page; a held-down arrow key sends about 100 bytes a second.
	keysPerSec = 256
	keyBurst   = 1024
	// resizeCost is what one window change counts for, in bytes of key presses.
	resizeCost = 4
)

// windowSize is the client's window, cut to a size worth drawing for.
func windowSize(w ssh.Window) (width, height int) {
	return clamp(w.Width, 0, maxCols), clamp(w.Height, 0, maxRows)
}

// withConnLimits refuses over-long commands before anything parses them, and
// drops a connection that has sent more than maxInbound or outlived life. The
// server's own MaxTimeout is a read deadline, which a stuck session never reaches.
func withConnLimits(life time.Duration) ssh.Option {
	return func(srv *ssh.Server) error {
		srv.SessionRequestCallback = func(s ssh.Session, _ string) bool {
			return len(s.RawCommand()) <= maxCommandLen
		}
		srv.ConnCallback = func(ctx ssh.Context, c net.Conn) net.Conn {
			lc := &limitedConn{Conn: c, left: maxInbound}
			lc.expire = time.AfterFunc(life, func() { _ = c.Close() })
			ctx.SetValue(connKey{}, lc)
			return lc
		}
		return nil
	}
}

var errTooMuchInput = errors.New("client sent too much data")

// limitedConn fails reads once its budget is spent. Only the SSH transport's
// single read loop calls Read, so left needs no lock.
type limitedConn struct {
	net.Conn
	left   int
	expire *time.Timer
	keys   pacer
}

// connKey finds a session's limitedConn in its context.
type connKey struct{}

func (c *limitedConn) Read(b []byte) (int, error) {
	if c.left <= 0 {
		return 0, errTooMuchInput
	}
	n, err := c.Conn.Read(b[:min(len(b), c.left)])
	c.left -= n
	return n, err
}

func (c *limitedConn) Close() error {
	c.expire.Stop()
	return c.Conn.Close()
}

// pacer holds input to keysPerSec. All sessions on a connection share one.
type pacer struct {
	mu    sync.Mutex
	spent time.Time // when the input so far is paid for
}

// wait blocks until n more bytes of input are due.
func (p *pacer) wait(ctx context.Context, n int) {
	const perByte = time.Second / keysPerSec
	p.mu.Lock()
	if full := time.Now().Add(-keyBurst * perByte); p.spent.Before(full) {
		p.spent = full
	}
	p.spent = p.spent.Add(time.Duration(n) * perByte)
	d := time.Until(p.spent)
	p.mu.Unlock()
	if d <= 0 {
		return
	}
	select {
	case <-time.After(d):
	case <-ctx.Done():
	}
}

func pacerOf(s ssh.Session) *pacer {
	if c, ok := s.Context().Value(connKey{}).(*limitedConn); ok {
		return &c.keys
	}
	return &pacer{}
}

// pacedInput is a session's key presses, held to its connection's pace.
type pacedInput struct {
	ssh.Session
	pace *pacer
}

func (in pacedInput) Read(b []byte) (int, error) {
	n, err := in.Session.Read(b)
	in.pace.wait(in.Context(), n)
	return n, err
}

// sessionGuard wraps every session, outermost. It ends a session whose handler
// panics (sessions run in their own goroutines, where a panic would otherwise
// take down the whole server), and afterwards keeps reading window changes: the
// SSH library blocks on that channel, and with nobody reading, a resize sent as
// the session ends would keep the connection open for good.
func sessionGuard(next ssh.Handler) ssh.Handler {
	return func(s ssh.Session) {
		_, resizes, isPty := s.Pty()
		defer func() {
			if r := recover(); r != nil {
				fmt.Printf("session panic: %v\n%s", r, debug.Stack())
				_ = s.Exit(1)
			}
			if isPty {
				go func() {
					for range resizes { // closed when the client goes
					}
				}()
			}
		}()
		next(s)
	}
}

// maxLogLine caps a log line; most of it is client-supplied.
const maxLogLine = 300

// cleanLogger keeps control characters in usernames and commands out of the
// logs, where they could forge lines or drive the reader's terminal.
type cleanLogger struct{ out *log.Logger }

func (l cleanLogger) Printf(format string, v ...any) {
	l.out.Print(cleanText(fmt.Sprintf(format, v...), maxLogLine))
}
