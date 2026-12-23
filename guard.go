package main

import (
	"errors"
	"fmt"
	"log"
	"net"
	"runtime/debug"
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
		srv.ConnCallback = func(_ ssh.Context, c net.Conn) net.Conn {
			lc := &limitedConn{Conn: c, left: maxInbound}
			lc.expire = time.AfterFunc(life, func() { _ = c.Close() })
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
}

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
