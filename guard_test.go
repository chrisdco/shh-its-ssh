package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"io"
	"log"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/ssh"
	"github.com/charmbracelet/wish"
	"github.com/charmbracelet/wish/scp"
	gossh "golang.org/x/crypto/ssh"
)

// serveSSH starts a real server on a loopback port and returns a function that
// opens a connection to it.
func serveSSH(t *testing.T, opts ...ssh.Option) (*ssh.Server, func() *gossh.Client) {
	t.Helper()
	srv, addr := listenSSH(t, opts...)
	return srv, func() *gossh.Client {
		t.Helper()
		c, err := gossh.Dial("tcp", addr, &gossh.ClientConfig{
			User: "nova", HostKeyCallback: gossh.InsecureIgnoreHostKey(),
		})
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
}

func listenSSH(t *testing.T, opts ...ssh.Option) (*ssh.Server, string) {
	t.Helper()
	_, hostKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := gossh.MarshalPrivateKey(hostKey, "")
	if err != nil {
		t.Fatal(err)
	}
	srv, err := wish.NewServer(append(opts, wish.WithHostKeyPEM(pem.EncodeToMemory(block)))...)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	return srv, l.Addr().String()
}

func newSession(t *testing.T, c *gossh.Client) *gossh.Session {
	t.Helper()
	s, err := c.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// `scp -f` with no path panics inside wish's scp middleware.
func TestPanicEndsOnlyThatSession(t *testing.T) {
	_, dial := serveSSH(t, wish.WithMiddleware(
		cliMiddleware,
		scp.Middleware(scp.NewFSReadHandler(buildAssetFS()), nil),
		sessionGuard,
	))
	if err := newSession(t, dial()).Run("scp -f"); err == nil {
		t.Fatal("a malformed scp command should exit non-zero")
	}
	out, err := newSession(t, dial()).Output("whoami")
	if err != nil || !strings.Contains(string(out), fullName) {
		t.Fatalf("the server should still answer: %q %v", out, err)
	}
}

func TestOverlongCommandIsRefused(t *testing.T) {
	_, dial := serveSSH(t, withConnLimits(time.Minute, newLobby(time.Minute, 10)), wish.WithMiddleware(cliMiddleware))
	c := dial()
	if err := newSession(t, c).Run(strings.Repeat("a", maxCommandLen+1)); err == nil {
		t.Fatal("an over-long command should be refused")
	}
	if out, err := newSession(t, c).Output("whoami"); err != nil || !strings.Contains(string(out), fullName) {
		t.Fatalf("a normal command should still run: %q %v", out, err)
	}
}

func TestConnectionInputIsBounded(t *testing.T) {
	_, dial := serveSSH(t, withConnLimits(time.Minute, newLobby(time.Minute, 10)), wish.WithMiddleware(cliMiddleware))
	s := newSession(t, dial())
	env := gossh.Marshal(struct{ K, V string }{"K", strings.Repeat("x", 100_000)})
	for sent := 0; sent <= 2*maxInbound; sent += len(env) {
		if _, err := s.SendRequest("env", true, env); err != nil {
			return
		}
	}
	t.Fatal("the connection should be dropped once it has sent maxInbound")
}

func TestWindowSizeIsCapped(t *testing.T) {
	w, h := windowSize(ssh.Window{Width: 1<<32 - 1, Height: 1<<32 - 1})
	if w != maxCols || h != maxRows {
		t.Fatalf("windowSize = %dx%d", w, h)
	}
	if w, h := windowSize(ssh.Window{Width: 120, Height: 40}); w != 120 || h != 40 {
		t.Fatalf("a normal window must pass through, got %dx%d", w, h)
	}
}

func TestSFTPCountsAgainstTheRateLimit(t *testing.T) {
	l := newLimiter(1, time.Minute)
	_, dial := serveSSH(t, withSFTP(buildAssetFS(), rateLimitMiddleware(l, l)))
	banner := func() string {
		s := newSession(t, dial())
		in, _ := s.StdinPipe()
		out, _ := s.StdoutPipe()
		errs, _ := s.StderrPipe()
		if err := s.RequestSubsystem("sftp"); err != nil {
			t.Fatal(err)
		}
		_ = in.Close()
		_, _ = io.Copy(io.Discard, out)
		b, _ := io.ReadAll(errs)
		return string(b)
	}
	if got := banner(); got != "" {
		t.Fatalf("the first sftp session should be served, got %q", got)
	}
	if got := banner(); !strings.Contains(got, "Too many connections") {
		t.Fatalf("the second should be refused, got %q", got)
	}
}

// openPTY starts a connection with a terminal attached and no shell yet.
func openPTY(t *testing.T, c *gossh.Client) *gossh.Session {
	t.Helper()
	s := newSession(t, c)
	if err := s.RequestPty("xterm", 24, 80, gossh.TerminalModes{}); err != nil {
		t.Fatal(err)
	}
	return s
}

// Resizes sent as a session ends used to block the SSH library on a channel
// nobody read any more, so the connection was never let go.
func TestResizingAsTheSessionEndsLetsTheConnectionGo(t *testing.T) {
	started, finish := make(chan struct{}), make(chan struct{})
	srv, dial := serveSSH(t, wish.WithMiddleware(func(ssh.Handler) ssh.Handler {
		return func(ssh.Session) { close(started); <-finish }
	}, sessionGuard))
	c := dial()
	s := openPTY(t, c)
	if err := s.Shell(); err != nil {
		t.Fatal(err)
	}
	<-started
	for i := range 20 {
		_ = s.WindowChange(24, 80+i)
	}
	close(finish)
	_ = s.Wait()
	_ = c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatal("the server is still holding the connection:", err)
	}
}

// Without a shell no handler runs to read the resizes; the time limit has to
// close the connection.
func TestStuckConnectionIsClosedAtTheTimeLimit(t *testing.T) {
	closed := make(chan struct{})
	notify := func(srv *ssh.Server) error {
		wrap := srv.ConnCallback
		srv.ConnCallback = func(ctx ssh.Context, c net.Conn) net.Conn {
			return wrap(ctx, &closeNotifier{Conn: c, closed: closed})
		}
		return nil
	}
	_, dial := serveSSH(t, withConnLimits(time.Second, newLobby(time.Second, 10)), notify, wish.WithMiddleware(cliMiddleware, sessionGuard))
	c := dial()
	s := openPTY(t, c)
	go func() {
		for i := range 5000 {
			if s.WindowChange(24, 80+i%50) != nil {
				return
			}
		}
	}()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the connection outlived its limit")
	}
}

type closeNotifier struct {
	net.Conn
	once   sync.Once
	closed chan struct{}
}

func (c *closeNotifier) Close() error {
	c.once.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

func TestLogLinesAreClean(t *testing.T) {
	var out strings.Builder
	cleanLogger{log.New(&out, "", 0)}.Printf("%s connect", "evil\x1b[2J\n2026/01/01 forged"+strings.Repeat("x", 1000))
	if got := out.String(); strings.Contains(got, "\x1b") || strings.Count(got, "\n") != 1 || len(got) > maxLogLine+1 {
		t.Fatalf("log line = %q", got)
	}
}

func TestOneConnectionLeavesRoomForOthersAtItsAddress(t *testing.T) {
	_, dial := serveSSH(t, wish.WithMiddleware(cliMiddleware,
		rateLimitMiddleware(newLimiter(2, time.Minute), newLimiter(6, time.Minute))))
	busy := dial()
	for i := range 10 {
		if err := newSession(t, busy).Run("whoami"); (err == nil) != (i < 2) {
			t.Fatalf("session %d on one connection: %v", i+1, err)
		}
	}
	// Only the two sessions it was given count for the address, so four are left.
	for i := range 4 {
		if err := newSession(t, dial()).Run("whoami"); err != nil {
			t.Fatalf("visitor %d at the same address was refused: %v", i+1, err)
		}
	}
	if err := newSession(t, dial()).Run("whoami"); err == nil {
		t.Fatal("the address as a whole should still have a limit")
	}
}

// Keys are free up to a burst and then handled at a steady rate.
func TestKeysArePaced(t *testing.T) {
	_, dial := serveSSH(t, withConnLimits(time.Minute, newLobby(time.Minute, 10)),
		wish.WithMiddleware(teaMiddleware(newHub(newStore()))))
	run := func(keys int) time.Duration {
		s := openPTY(t, dial())
		s.Stdin = strings.NewReader(strings.Repeat("\x1b[A", keys) + "q")
		start := time.Now()
		if err := s.Shell(); err != nil {
			t.Fatal(err)
		}
		_ = s.Wait()
		return time.Since(start)
	}
	if d := run((keyBurst + keysPerSec) / 3); d < 900*time.Millisecond {
		t.Errorf("a second's worth of keys past the burst took %v", d)
	}
}

func TestPacerLeavesVisitorsAlone(t *testing.T) {
	var p pacer
	start := time.Now()
	p.wait(context.Background(), keyBurst-50) // a paste
	if d := time.Since(start); d > 100*time.Millisecond {
		t.Errorf("a paste within the burst waited %v", d)
	}
	p = pacer{}
	for range 30 { // a held-down arrow key, ten times faster than it repeats
		p.wait(context.Background(), 3)
		time.Sleep(3 * time.Millisecond)
	}
	if d := time.Since(p.spent); d < time.Second {
		t.Errorf("a held-down key used up the burst: %v left", d)
	}
}

// dialTCP connects without speaking SSH. The channel closes when the server
// hangs up.
func dialTCP(t *testing.T, addr string) <-chan struct{} {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if _, err := c.Read(make([]byte, 1)); err != nil { // the server's greeting
		t.Fatal(err)
	}
	gone := make(chan struct{})
	go func() { _, _ = io.Copy(io.Discard, c); close(gone) }()
	return gone
}

func waitGone(t *testing.T, gone <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-gone:
	case <-time.After(3 * time.Second):
		t.Fatal(what)
	}
}

func TestConnectionsWithoutASessionAreLimited(t *testing.T) {
	many := newLimiter(100, time.Minute)
	_, addr := listenSSH(t, withConnLimits(time.Minute, newLobby(time.Minute, 3)),
		wish.WithMiddleware(cliMiddleware, rateLimitMiddleware(many, many)))
	first, second := dialTCP(t, addr), dialTCP(t, addr)

	// Visitors come and go, and stay, without being held up or using a place.
	visitors := []*gossh.Client{}
	for range 6 {
		c, err := gossh.Dial("tcp", addr, &gossh.ClientConfig{User: "nova", HostKeyCallback: gossh.InsecureIgnoreHostKey()})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if err := newSession(t, c).Run("whoami"); err != nil {
			t.Fatal(err)
		}
		visitors = append(visitors, c)
	}
	select {
	case <-first:
		t.Fatal("a connection was dropped with places left")
	default:
	}

	dialTCP(t, addr)
	dialTCP(t, addr)
	waitGone(t, first, "the oldest connection should make room")
	select {
	case <-second:
		t.Fatal("only the oldest should go")
	default:
	}
	for _, c := range visitors {
		if err := newSession(t, c).Run("whoami"); err != nil {
			t.Fatal("a visitor with a session was dropped:", err)
		}
	}
}

func TestConnectionMustStartASessionInTime(t *testing.T) {
	many := newLimiter(100, time.Minute)
	_, addr := listenSSH(t, withConnLimits(time.Minute, newLobby(300*time.Millisecond, 10)),
		wish.WithMiddleware(cliMiddleware, rateLimitMiddleware(many, many)))
	c, err := gossh.Dial("tcp", addr, &gossh.ClientConfig{User: "nova", HostKeyCallback: gossh.InsecureIgnoreHostKey()})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := newSession(t, c).Run("whoami"); err != nil {
		t.Fatal(err)
	}
	waitGone(t, dialTCP(t, addr), "a connection that never starts a session should be closed")
	if err := newSession(t, c).Run("whoami"); err != nil {
		t.Fatal("a visitor with a session was dropped:", err)
	}
}
