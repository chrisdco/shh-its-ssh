package main

import (
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/charmbracelet/ssh"
	"github.com/charmbracelet/wish"
)

// limiter is a simple per-key sliding-window rate limiter. Used to cap
// connections and guestbook posts per source IP.
type limiter struct {
	mu     sync.Mutex
	hits   map[string][]time.Time
	max    int
	window time.Duration
}

func newLimiter(max int, window time.Duration) *limiter {
	return &limiter{hits: map[string][]time.Time{}, max: max, window: window}
}

// allow records a hit for key and reports whether it's within the limit.
func (l *limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := time.Now().Add(-l.window)
	if len(l.hits) > maxTrackedKeys {
		l.pruneLocked(cutoff)
	}
	kept := l.hits[key][:0]
	for _, t := range l.hits[key] {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.max {
		l.hits[key] = kept
		return false
	}
	l.hits[key] = append(kept, time.Now())
	return true
}

// maxTrackedKeys bounds the limiter's memory: past it, keys with no hits left
// in the window are swept.
const maxTrackedKeys = 4096

func (l *limiter) pruneLocked(cutoff time.Time) {
	for k, ts := range l.hits {
		if len(ts) == 0 || !ts[len(ts)-1].After(cutoff) {
			delete(l.hits, k)
		}
	}
}

// cgnat is 100.64.0.0/10, the shared address space proxies often use.
var cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

// isSharedAddr reports whether an address is likely a proxy or NAT in front of
// many visitors rather than one visitor. Railway's TCP proxy (and most PaaS
// load balancers) don't pass the client IP through, so every visitor arrives
// from a private address — per-IP limits there would really be global limits.
func isSharedAddr(ip string) bool {
	p := net.ParseIP(ip)
	if p == nil {
		return false
	}
	return p.IsPrivate() || p.IsLoopback() || p.IsLinkLocalUnicast() || cgnat.Contains(p)
}

// remoteIP extracts the source IP (without port) from a session.
func remoteIP(s ssh.Session) string {
	if a, ok := s.RemoteAddr().(*net.TCPAddr); ok {
		return a.IP.String()
	}
	if host, _, err := net.SplitHostPort(s.RemoteAddr().String()); err == nil {
		return host
	}
	return s.RemoteAddr().String()
}

// rateLimitMiddleware rejects a session when its source IP has opened too many
// connections in the recent window. Connections from a shared (proxy/NAT)
// address each get the same limit to themselves, and together count against the
// much larger `shared` budget, so one busy minute behind the proxy can't lock
// everyone out.
func rateLimitMiddleware(perIP, shared *limiter) wish.Middleware {
	return func(next ssh.Handler) ssh.Handler {
		return func(s ssh.Session) {
			ip := remoteIP(s)
			// postKey is the IP, or the single connection at a shared address.
			ok := perIP.allow(postKey(s))
			if ok && isSharedAddr(ip) {
				ok = shared.allow(ip)
			}
			if !ok {
				_, _ = fmt.Fprintln(s.Stderr(), "Too many connections from your address — please try again in a minute.")
				_ = s.Exit(1)
				return
			}
			sessionStarted(s)
			next(s)
		}
	}
}
