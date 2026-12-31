package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/ssh"
	"github.com/charmbracelet/wish"
	lm "github.com/charmbracelet/wish/logging"
	"github.com/charmbracelet/wish/scp"
)

const (
	host = "0.0.0.0"
	port = 23234

	// Session limits keep a public, no-auth SSH server friendly on small
	// (e.g. free-tier) hosts: idle sessions are reaped and no session can be
	// held open forever. These are enforced entirely in-process — no provider
	// configuration is required.
	idleTimeout = 10 * time.Minute
	maxTimeout  = 30 * time.Minute

	// connsPerMin caps new connections per source IP per minute;
	// sharedConnsPerMin is the budget for a proxy/NAT address that stands in
	// for many visitors (see isSharedAddr).
	connsPerMin       = 12
	sharedConnsPerMin = 240
)

// ── Model ─────────────────────────────────────────────────────────────────────
type page int

const (
	pageHome page = iota
	pageReflections
	pageContacts
	pageArticle
	pageCreations
	pageSnake     // hidden Snake game (easter egg)
	pageSecret    // hidden message screen (easter egg)
	pageBoot      // intro/boot sequence shown on connect
	pageGuestbook // live presence + shared guestbook wall
	pageConsole   // Claude Code-style command prompt
	pageDemo      // a playable project demo (demos.go)
)

type model struct {
	page          page
	navIndex      int // index into homeNav()
	createIndex   int // creations list cursor
	reflIndex     int // reflections list cursor
	articleOpen   *article
	width, height int
	frame         int
	lastKey       time.Time   // for resting the animations
	resting       bool        // no loop is running until the next key
	tickEpoch     int         // identifies the live animation loop; stale ticks are dropped
	keyLog        []string    // recent landing-page keystrokes, for easter-egg detection
	snake         *snakeState // active hidden Snake game, if any

	// Connection-aware greeting, computed once at connect time.
	guestName  string
	greetWord  string
	clientHint string

	// Theming + secret hunt.
	renderer    *lipgloss.Renderer
	themeIndex  int
	portrait    portraitStyle // "p" cycles the styles, then off
	foundSnake  bool
	foundKonami bool

	// Live presence + guestbook (shared via hub).
	hub      *hub
	presence hubState
	input    string
	remoteIP string
	lastPost time.Time
	gbNote   string // transient guestbook status line

	// Scrollable Markdown reader for the open article.
	viewport viewport.Model

	// Claude Code-style console (pageConsole).
	console consoleState

	// Playable project demos (pageDemo); only the active one is non-nil.
	demo demoKind
	vim  *vimDemo
	lift *liftDemo
	buds *budsDemo

	styles styles
}

func initialModel() model {
	return model{page: pageBoot}
}

type tickMsg struct {
	epoch int
}

// tick schedules the next animation frame for a given loop identity (epoch).
func tick(epoch int) tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(_ time.Time) tea.Msg {
		return tickMsg{epoch: epoch}
	})
}

// restAfter is how long the animations keep going without a key press. Every
// frame sent counts as activity to the SSH server, so without a rest a forgotten
// window would never reach idleTimeout.
const restAfter = 3 * time.Minute

func (m model) quiet() bool { return !m.lastKey.IsZero() && time.Since(m.lastKey) > restAfter }

// wake restarts the animation of the page being shown.
func (m model) wake() (model, tea.Cmd) {
	m.resting = false
	m.tickEpoch++
	if m.page == pageDemo {
		return m, demoTick(m.tickEpoch)
	}
	return m, tick(m.tickEpoch)
}

func (m model) Init() tea.Cmd {
	if m.hub != nil {
		return tea.Batch(tick(m.tickEpoch), hubSnapshotCmd(m.hub))
	}
	return tick(m.tickEpoch)
}

// hubSnapshotCmd delivers the hub's current state to this program once, so a
// freshly-connected session sees presence/guestbook immediately.
func hubSnapshotCmd(h *hub) tea.Cmd {
	return func() tea.Msg { return hubMsg(h.snapshot()) }
}

// goHome returns to the landing page and restarts the animation loop. A fresh
// epoch guarantees exactly one live tick loop even after rapid navigation.
func (m model) goHome() (model, tea.Cmd) {
	m.page = pageHome
	m.keyLog = nil
	m.snake = nil
	m.input = ""
	m.gbNote = ""
	m.tickEpoch++
	return m, tick(m.tickEpoch)
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		// Re-wrap an open article to the new size, keeping the reading position.
		if m.page == pageArticle && m.articleOpen != nil {
			off := m.viewport.YOffset
			m = m.openArticle(*m.articleOpen)
			m.viewport.SetYOffset(off)
		}

	case tickMsg:
		// Drop frames from a superseded loop, and only keep animating while the
		// landing page (the only animated view) is on screen.
		if msg.epoch != m.tickEpoch {
			return m, nil
		}
		m.frame++
		if m.page == pageBoot {
			if m.frame > bootFrames {
				m.page = pageHome
				m.frame = 0
			}
			return m, tick(m.tickEpoch)
		}
		if m.page == pageHome {
			if m.resting = m.quiet(); m.resting {
				return m, nil
			}
			return m, tick(m.tickEpoch)
		}
		return m, nil

	case snakeTickMsg:
		// Advance the hidden Snake game; stop the loop if it's been superseded
		// or the game ended.
		if msg.epoch != m.tickEpoch || m.page != pageSnake || m.snake == nil {
			return m, nil
		}
		m.snake.step()
		if m.snake.dead {
			return m, nil
		}
		return m, snakeTick(m.tickEpoch)

	case demoTickMsg:
		return m.stepDemo(msg)

	case hubMsg:
		m.presence = hubState(msg)
		return m, nil

	case tea.KeyMsg:
		m.lastKey = time.Now()
		if m.resting {
			var tick tea.Cmd
			m, tick = m.wake()
			next, cmd := m.Update(msg)
			return next, tea.Batch(tick, cmd)
		}

		// Global: "t" cycles color palettes from any page — except where the
		// visitor is typing (guestbook, console), where it's just text.
		if msg.String() == "t" && m.page != pageGuestbook && m.page != pageConsole && m.page != pageDemo {
			m.themeIndex = (m.themeIndex + 1) % len(themes)
			if m.renderer != nil {
				m.styles = makeStyles(m.renderer, themes[m.themeIndex])
			}
			if m.page == pageArticle && m.articleOpen != nil { // recolor the open article
				off := m.viewport.YOffset
				m = m.openArticle(*m.articleOpen)
				m.viewport.SetYOffset(off)
			}
			return m, nil
		}

		switch m.page {
		case pageBoot:
			// Any key skips the intro.
			if k := msg.String(); k == "q" || k == "ctrl+c" {
				return m, tea.Quit
			}
			return m.goHome()

		case pageHome:
			// Buffer keystrokes and watch for hidden sequences before handling
			// normal navigation (see the Easter eggs section).
			m.keyLog = append(m.keyLog, msg.String())
			if len(m.keyLog) > 12 {
				m.keyLog = m.keyLog[len(m.keyLog)-12:]
			}
			if endsWith(m.keyLog, konamiCode) {
				m.keyLog = nil
				m.foundKonami = true
				m.page = pageSecret
				return m, nil
			}
			if endsWith(m.keyLog, snakeCode) {
				m.keyLog = nil
				m.foundSnake = true
				return m.startSnake()
			}

			nav := homeNav()
			switch msg.String() {
			case "p":
				m.portrait = (m.portrait + 1) % numPortraitStyles
			case "/", ":":
				return m.openConsole()
			case "left", "h", "shift+tab":
				m.navIndex = (m.navIndex - 1 + len(nav)) % len(nav)
			case "right", "l", "tab":
				m.navIndex = (m.navIndex + 1) % len(nav)
			case "enter":
				switch nav[m.navIndex%len(nav)] {
				case "Creations":
					m.page = pageCreations
				case "Reflections":
					m.page = pageReflections
				case "Contacts":
					m.page = pageContacts
				case "Guestbook":
					return m.goGuestbook()
				case "Console":
					return m.openConsole()
				}
			case "q", "ctrl+c":
				return m, tea.Quit
			}

		case pageReflections:
			switch msg.String() {
			case "up", "k":
				if m.reflIndex > 0 {
					m.reflIndex--
				}
			case "down", "j":
				if m.reflIndex < len(publishedArticles())-1 {
					m.reflIndex++
				}
			case "enter":
				if pub := publishedArticles(); m.reflIndex < len(pub) {
					return m.openArticle(pub[m.reflIndex]), nil
				}
			case "esc":
				return m.goHome()
			case "q", "ctrl+c":
				return m, tea.Quit
			}

		case pageSnake:
			if m.snake == nil {
				return m.goHome()
			}
			switch msg.String() {
			case "up", "k":
				m.snake.turn(point{0, -1})
			case "down", "j":
				m.snake.turn(point{0, 1})
			case "left", "h":
				m.snake.turn(point{-1, 0})
			case "right", "l":
				m.snake.turn(point{1, 0})
			case "r":
				if m.snake.dead {
					return m.startSnake()
				}
			case "esc":
				return m.goHome()
			case "q", "ctrl+c":
				return m, tea.Quit
			}

		case pageGuestbook:
			// A simple text input: type a message, enter posts it to the wall.
			switch msg.Type {
			case tea.KeyEnter:
				m = m.postGuestbook()
			case tea.KeyBackspace, tea.KeyDelete:
				if r := []rune(m.input); len(r) > 0 {
					m.input = string(r[:len(r)-1])
				}
				m.gbNote = ""
			case tea.KeySpace:
				if len([]rune(m.input)) < maxGuestLen {
					m.input += " "
				}
				m.gbNote = ""
			case tea.KeyRunes:
				room := max(0, maxGuestLen-len([]rune(m.input)))
				m.input += string(msg.Runes[:min(room, len(msg.Runes))]) // a paste arrives whole
				m.gbNote = ""
			case tea.KeyEsc:
				if m.input != "" {
					m.input = ""
				} else {
					return m.goHome()
				}
			case tea.KeyCtrlC:
				return m, tea.Quit
			}

		case pageArticle:
			switch msg.String() {
			case "esc":
				m.page = pageReflections
			case "q", "ctrl+c":
				return m, tea.Quit
			default:
				// Everything else (arrows, j/k, pgup/pgdn, space) scrolls.
				var cmd tea.Cmd
				m.viewport, cmd = m.viewport.Update(msg)
				return m, cmd
			}

		case pageCreations:
			switch msg.String() {
			case "up", "k":
				if m.createIndex > 0 {
					m.createIndex--
				}
			case "down", "j":
				if m.createIndex < len(creations)-1 {
					m.createIndex++
				}
			case "enter", "d":
				return m.startDemo(creations[m.createIndex].demo)
			case "esc":
				return m.goHome()
			case "q", "ctrl+c":
				return m, tea.Quit
			}

		case pageConsole:
			return m.updateConsole(msg)

		case pageDemo:
			return m.updateDemo(msg)

		case pageContacts, pageSecret:
			switch msg.String() {
			case "esc":
				return m.goHome()
			case "q", "ctrl+c":
				return m, tea.Quit
			}
		}
	}
	return m, nil
}

func (m model) View() string {
	// Guard against terminals too small to lay out the UI.
	if m.width > 0 && (m.width < 50 || m.height < 12) {
		return m.styles.dim.Render(fmt.Sprintf(
			"\n  Terminal too small to render this portfolio.\n"+
				"  Please resize to at least 50x12 (current: %dx%d).\n",
			m.width, m.height))
	}

	return m.place(m.canvas().viewPage())
}

// viewPage draws the current page at the canvas width, from column 0.
func (m model) viewPage() string {
	switch m.page {
	case pageBoot:
		return m.viewBoot()
	case pageHome:
		return m.viewHome()
	case pageReflections:
		return m.viewReflections()
	case pageContacts:
		return m.viewContacts()
	case pageArticle:
		return m.viewArticle()
	case pageCreations:
		return m.viewCreations()
	case pageSnake:
		if m.snake == nil {
			return ""
		}
		return m.viewSnake()
	case pageSecret:
		return m.viewSecret()
	case pageGuestbook:
		return m.viewGuestbook()
	case pageConsole:
		return m.viewConsole()
	case pageDemo:
		return m.viewDemo()
	}
	return ""
}

func (m model) viewReflections() string {
	var body strings.Builder
	for i, a := range publishedArticles() {
		body.WriteString(m.marker(i == m.reflIndex) + m.item(a.title, i == m.reflIndex) + "\n")
		for _, l := range strings.Split(m.wrapText(a.summary, m.prose()-2), "\n") {
			body.WriteString("  " + m.styles.dim.Render(l) + "\n")
		}
		body.WriteString("\n")
	}
	return m.screen(m.header("Reflections", "how the projects were built"), body.String(),
		m.hints("↑ ↓", "select", "enter", "read", "esc", "back"))
}

func (m model) viewContacts() string {
	var body strings.Builder
	for _, c := range contacts {
		body.WriteString(m.styles.dim.Render(pad(c.name, 12)) + m.renderLink(m.styles.body.Render(c.display), c.url) + "\n")
	}
	body.WriteString("\n" + m.styles.dim.Render(m.wrapText("From your own shell, `ssh <host> card` prints a QR code. Scan it to save my email and website to your phone.", m.prose())))
	return m.screen(m.header("Contacts", "where to find me"), body.String(), m.hints("esc", "back"))
}

func (m model) viewCreations() string {
	head := m.header("Creations", "things I've built")
	keys := []string{"↑ ↓", "browse"}
	if m.createIndex < len(creations) && creations[m.createIndex].demo != demoNone {
		keys = append(keys, "enter", "play the demo")
	}
	foot := m.hints(append(keys, "esc", "back")...)

	// The detail block is as tall as the longest summary, so nothing below the
	// list moves while browsing.
	w := m.prose()
	detailH := 0
	for _, c := range creations {
		detailH = max(detailH, lipgloss.Height(m.wrapText(c.summary, w)))
	}
	var detail string
	if m.createIndex < len(creations) {
		c := creations[m.createIndex]
		detail = m.styles.body.Render(m.wrapText(c.summary, w)) + "\n" +
			m.renderLink(m.styles.dim.Render(strings.TrimPrefix(c.where(), "https://")), c.url)
	}
	detailH++ // the link
	detail += strings.Repeat("\n", max(0, detailH-lipgloss.Height(detail)))

	recent := ""
	if r := recentRepos(); len(r) > 0 {
		recent = "\n\n" + m.styles.dim.Render(truncate("recently pushed: "+strings.Join(r, ", "), w))
	}

	// Whatever height is left goes to the list, which scrolls with the cursor.
	rows := len(creations)
	if m.height > 0 {
		fixed := strings.Count(head, "\n") + 1 + detailH + 1 + lipgloss.Height(foot)
		if m.height-fixed-2 < rows {
			recent = ""
		}
		rows = min(rows, max(3, m.height-fixed))
	}
	const nameW = 22
	techW := clamp(m.width-2-nameW-6, 12, 36)
	from, to := window(len(creations), m.createIndex, rows)
	var list strings.Builder
	for i := from; i < to; i++ {
		c := creations[i]
		tech := pad(fitList(c.tech, techW-2), techW)
		row := m.marker(i == m.createIndex) + m.item(pad(c.name, nameW), i == m.createIndex)
		// Edge rows say when there's more to scroll to.
		switch {
		case i == from && from > 0:
			row += m.styles.dim.Render("↑ more")
		case i == to-1 && to < len(creations):
			row += m.styles.dim.Render("↓ more")
		case c.demo != demoNone:
			row += m.styles.dim.Render(tech) + m.styles.name.Render("▸ play")
		default:
			row += m.styles.dim.Render(strings.TrimRight(tech, " "))
		}
		list.WriteString(row + "\n")
	}
	return m.screen(head, list.String()+"\n"+detail+recent, foot)
}

// ── Connection-aware greeting ─────────────────────────────────────────────────
// greetWord picks a salutation from the server's local time of day (this is
// chris's clock, not the visitor's — SSH doesn't reliably expose the client's
// timezone).
func greetWord(t time.Time) string {
	switch h := t.Hour(); {
	case h < 5:
		return "Burning the midnight oil"
	case h < 12:
		return "Good morning"
	case h < 17:
		return "Good afternoon"
	default:
		return "Good evening"
	}
}

// greetingName uses the SSH username the visitor connected as (e.g.
// `ssh nova@host` → "nova"), falling back to a friendly placeholder for the
// usual anonymous logins.
func greetingName(s ssh.Session) string {
	switch u := cleanText(s.User(), maxNameLen); strings.ToLower(u) {
	case "", "root", "guest", "anonymous", "user", "ssh", "visitor":
		return "stranger"
	default:
		return u
	}
}

// maxNameLen caps a visitor's display name (it lands in the shared guestbook).
const maxNameLen = 24

// cleanText makes untrusted input (SSH usernames, guestbook posts) safe to
// render to other people's terminals: it drops control characters — which would
// otherwise let a visitor inject escape sequences into everyone's screen — and
// invisible formatting such as text-direction overrides, and caps the length in
// runes.
func cleanText(s string, max int) string {
	var b strings.Builder
	n := 0
	for _, r := range strings.TrimSpace(s) {
		if n >= max {
			break
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}

// clientHint summarises the visitor's SSH client and terminal, e.g.
// "OpenSSH_9.6 · xterm-256color".
func clientHint(s ssh.Session, pty ssh.Pty) string {
	// Both the client version and $TERM are client-supplied: sanitize them.
	cv := cleanText(s.Context().ClientVersion(), 64)
	cv = strings.TrimPrefix(cv, "SSH-2.0-")
	cv = strings.TrimPrefix(cv, "SSH-1.99-")
	if i := strings.IndexByte(cv, ' '); i > 0 {
		cv = cv[:i]
	}
	if cv == "" {
		cv = "unknown client"
	}
	term := cleanText(pty.Term, 32)
	if term == "" {
		return cv
	}
	return cv + " · " + term
}

// ── SSH Server ────────────────────────────────────────────────────────────────
func main() {
	p := os.Getenv("PORT")
	if p == "" {
		p = fmt.Sprintf("%d", port)
	}

	// Allow a stable host key to be supplied via the environment (e.g. a
	// platform secret) so the server's identity survives redeploys. If unset,
	// wish generates an ephemeral key on first start.
	if key := os.Getenv("SSH_HOST_KEY"); key != "" {
		if err := os.MkdirAll(".ssh", 0700); err != nil {
			fmt.Println("could not create .ssh dir:", err)
		} else if err := os.WriteFile(".ssh/term_info_ed25519", []byte(key), 0600); err != nil {
			fmt.Println("could not write host key:", err)
		}
	}

	// In-memory files served read-only over scp (vCard, resume, business card).
	assetFS := buildAssetFS()
	// Shared live state (presence + guestbook), persisted when $DATA_DIR is set.
	h := newHub(newStore())
	// Cap connections per source IP to keep a public, no-auth server civil.
	connLimiter := newLimiter(connsPerMin, time.Minute)
	sharedLimiter := newLimiter(sharedConnsPerMin, time.Minute)
	// Live "recently pushed" data for Creations / `now` (GITHUB_LIVE=0 to skip).
	ghCtx, ghStop := context.WithCancel(context.Background())
	defer ghStop()
	startGitHubActivity(ghCtx)

	// Guestbook moderation over SSH for the holder of $ADMIN_PUBKEY (admin.go).
	admin := adminKeyFromEnv()

	// Every session passes through these first; SFTP needs them passed in.
	gate := []wish.Middleware{
		rateLimitMiddleware(connLimiter, sharedLimiter),     // reject IPs that connect too often
		lm.MiddlewareWithLogger(cleanLogger{log.Default()}), // logging
		sessionGuard, // panics and leaks stay inside one session (outermost)
	}

	opts := []ssh.Option{
		wish.WithAddress(fmt.Sprintf("%s:%s", host, p)),
		wish.WithHostKeyPath(".ssh/term_info_ed25519"),
		wish.WithIdleTimeout(idleTimeout),
		wish.WithMaxTimeout(maxTimeout),
		withConnLimits(maxTimeout+time.Minute, newLobby(sessionGrace, maxWaiting)),
		withSFTP(assetFS, gate...), // read-only SFTP so modern `scp`/`sftp` work
	}
	if admin != nil {
		// Still open to everyone, but now the server learns which key a client used.
		opts = append(opts, withOpenAuth()...)
	}
	opts = append(opts,
		wish.WithMiddleware(append([]wish.Middleware{
			// Innermost: the interactive TUI (PTY + no command). teaMiddleware
			// builds the per-session model and registers it with the hub.
			teaMiddleware(h),
			cliMiddleware,             // `ssh host <cmd>` and pipes → plaintext
			adminMiddleware(h, admin), // `ssh host admin …`, admin key only
			scp.Middleware(scp.NewFSReadHandler(assetFS), nil), // `scp host:file .` downloads (read-only)
		}, gate...)...),
	)
	s, err := wish.NewServer(opts...)
	if err != nil {
		fmt.Println("could not create server:", err)
		os.Exit(1)
	}

	done := make(chan os.Signal, 1)
	signal.Notify(done, os.Interrupt, syscall.SIGINT, syscall.SIGTERM)

	fmt.Printf("SSH portfolio listening on port %s\n", p)
	go func() {
		if err := s.ListenAndServe(); err != nil && err != ssh.ErrServerClosed {
			fmt.Println("could not listen:", err)
			os.Exit(1) // let the host restart us rather than sit here serving nobody
		}
	}()
	<-done

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil && err != ssh.ErrServerClosed {
		fmt.Println("could not shut down gracefully:", err)
	}
}
