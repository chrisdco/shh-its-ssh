package main

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"
	_ "time/tzdata" // the Alpine runtime image ships no zoneinfo

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/ssh"
	"github.com/charmbracelet/wish"
)

const (
	maxGuestEntries = 50
	maxGuestLen     = 120
	postsPerMin     = 6 // per-IP guestbook posts per minute
)

type guestEntry struct{ name, text string }

type hubState struct {
	count   int
	visits  int
	entries []guestEntry
}

// hubMsg delivers a fresh presence/guestbook snapshot to a session's program.
type hubMsg hubState

// hub is the shared live state across every connected session: who's online, the
// all-time visit count, and the guestbook wall. Presence is in-memory (a "right
// now" thing); the guestbook + visit count are persisted via store when a data
// dir is configured, so they survive restarts.
type hub struct {
	mu       sync.Mutex
	programs map[*tea.Program]chan hubState // the newest state each has yet to see
	entries  []guestEntry
	visits   int
	posts    *limiter
	store    *store
	saving   sync.Mutex // held while writing to store; never take it under mu
	blocked  []string   // $BLOCKED_WORDS, lowercased
}

func newHub(st *store) *hub {
	visits, entries := st.load()
	return &hub{
		programs: map[*tea.Program]chan hubState{},
		entries:  entries,
		visits:   visits,
		posts:    newLimiter(postsPerMin, time.Minute),
		store:    st,
		blocked:  blockedWords(),
	}
}

func (h *hub) stateLocked() hubState {
	return hubState{
		count:   len(h.programs),
		visits:  h.visits,
		entries: append([]guestEntry(nil), h.entries...),
	}
}

func (h *hub) snapshot() hubState {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stateLocked()
}

// broadcast hands the current state to every program's feed, in place of one
// still waiting there, so it never blocks and a slow program misses only steps
// in between.
func (h *hub) broadcast() {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := h.stateLocked()
	for _, next := range h.programs {
		select {
		case <-next:
		default:
		}
		next <- st
	}
}

// feed sends a program its states, one at a time. Send blocks until the program
// takes it or has ended.
func feed(p *tea.Program, next <-chan hubState) {
	for st := range next {
		p.Send(hubMsg(st))
	}
}

// save writes the current state to disk. Saves take turns and each one reads the
// state when its turn comes, so an older copy never lands on top of a newer one.
func (h *hub) save() {
	h.saving.Lock()
	defer h.saving.Unlock()
	st := h.snapshot()
	h.store.save(st.visits, st.entries)
}

func (h *hub) join(p *tea.Program) {
	next := make(chan hubState, 1)
	go feed(p, next)
	h.mu.Lock()
	h.programs[p] = next
	h.visits++
	h.mu.Unlock()
	h.save()
	h.broadcast()
}

func (h *hub) leave(p *tea.Program) {
	h.mu.Lock()
	if next, ok := h.programs[p]; ok {
		close(next)
		delete(h.programs, p)
	}
	h.mu.Unlock()
	h.broadcast()
}

// post adds a guestbook entry, throttled per source key and filtered for spam
// (see admin.go). It returns "" on success, or a note for the poster explaining
// why it was held back (the caller keeps the draft).
func (h *hub) post(ip, name, text string) string {
	text = cleanText(text, maxGuestLen)
	name = cleanText(name, maxNameLen)
	if text == "" {
		return ""
	}
	if reason := spamReason(text, h.blocked); reason != "" {
		return reason
	}
	if !h.posts.allow(ip) {
		return "easy there — too many posts, try again shortly"
	}
	h.mu.Lock()
	h.entries = append(h.entries, guestEntry{name: name, text: text})
	if len(h.entries) > maxGuestEntries {
		h.entries = h.entries[len(h.entries)-maxGuestEntries:]
	}
	h.mu.Unlock()
	h.save()
	h.broadcast()
	return ""
}

func presenceLine(n int) string {
	switch {
	case n <= 1:
		return "you're the only one here right now"
	case n == 2:
		return "1 other person is here right now"
	default:
		return fmt.Sprintf("%d others are here right now", n-1)
	}
}

// postKey is the key visitors are throttled by: the visitor's IP, or — when the IP is
// a proxy shared by everyone — the individual connection.
func postKey(s ssh.Session) string {
	ip := remoteIP(s)
	if isSharedAddr(ip) {
		return ip + "|" + s.RemoteAddr().String()
	}
	return ip
}

// greetLocation is the timezone for the time-of-day greeting. SSH doesn't
// reveal the visitor's zone, so default to the audience's (India) rather than
// the server's UTC clock; override with GREETING_TZ.
func greetLocation() *time.Location {
	name := os.Getenv("GREETING_TZ")
	if name == "" {
		name = "Asia/Kolkata"
	}
	if loc, err := time.LoadLocation(name); err == nil {
		return loc
	}
	return time.Local
}

// ── Session → TUI wiring ──────────────────────────────────────────────────────

// newModel builds the per-session model: terminal size, the connection-aware
// greeting, a forced color profile, and a hub handle for live presence.
func newModel(s ssh.Session, pty ssh.Pty, h *hub) model {
	m := initialModel()
	m.width, m.height = windowSize(pty.Window)
	m.guestName = greetingName(s)
	m.greetWord = greetWord(time.Now().In(greetLocation()))
	m.clientHint = clientHint(s, pty)
	m.remoteIP = postKey(s)
	m.lastKey = time.Now()
	m.hub = h

	r := lipgloss.NewRenderer(s)
	r.SetColorProfile(profileFor(pty.Term))
	m.renderer = r
	m.styles = makeStyles(r, themes[m.themeIndex])
	return m
}

// teaMiddleware runs the Bubble Tea TUI for a PTY session and registers it with
// the hub for the lifetime of the connection. It mirrors wish's bubbletea
// middleware (window-size plumbing, graceful quit) but adds the join/leave so
// presence and the guestbook can broadcast to every live program.
func teaMiddleware(h *hub) wish.Middleware {
	return func(next ssh.Handler) ssh.Handler {
		return func(s ssh.Session) {
			pty, winCh, ok := s.Pty()
			if !ok {
				next(s)
				return
			}
			pace := pacerOf(s)
			p := tea.NewProgram(newModel(s, pty, h),
				tea.WithInput(pacedInput{s, pace}), tea.WithOutput(s), tea.WithAltScreen())

			ctx, cancel := context.WithCancel(s.Context())
			go func() {
				for {
					select {
					case <-ctx.Done():
						p.Quit()
						return
					case w, open := <-winCh:
						if !open { // the client is gone; wait for ctx
							winCh = nil
							continue
						}
						pace.wait(ctx, resizeCost)
						width, height := windowSize(w)
						p.Send(tea.WindowSizeMsg{Width: width, Height: height})
					}
				}
			}()

			h.join(p)
			if _, err := p.Run(); err != nil {
				fmt.Println("tui error:", err)
			}
			h.leave(p)
			p.Kill()
			cancel()
		}
	}
}
