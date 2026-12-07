package main

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/ssh"
	"github.com/charmbracelet/wish"
	lm "github.com/charmbracelet/wish/logging"
	"github.com/charmbracelet/wish/scp"
	"github.com/muesli/termenv"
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

// ── Themes ────────────────────────────────────────────────────────────────────
type theme struct {
	name            string
	accent, fg, dim lipgloss.Color
}

// themes[0] is the default. The rest are unlocked via the hidden Konami code and
// cycled with the "t" key (see the Easter eggs section).
var themes = []theme{
	{"teal", "#4ec9b0", "#d4d4d4", "#6a737d"},
	{"amber", "#e3b341", "#e6dcc8", "#8a7f6a"},
	{"synthwave", "#ff6ac1", "#d7c6ff", "#7c6f9b"},
	{"mono", "#c9d1d9", "#c9d1d9", "#586069"},
}

type styles struct {
	name, title, body, dim, hint, selected lipgloss.Style
}

func makeStyles(r *lipgloss.Renderer, t theme) styles {
	return styles{
		name:     r.NewStyle().Foreground(t.accent).Bold(true),
		title:    r.NewStyle().Foreground(t.accent).Underline(true),
		body:     r.NewStyle().Foreground(t.fg),
		dim:      r.NewStyle().Foreground(t.dim),
		hint:     r.NewStyle().Foreground(t.dim),
		selected: r.NewStyle().Foreground(t.accent).SetString("✦ "),
	}
}

// ── ASCII art ─────────────────────────────────────────────────────────────────
// Paste your ASCII name art here (generated from https://patorjk.com/software/taag/)
const asciiName = `
      __       _
 ____/ /  ____(_)__
/ __/ _ \/ __/ (_-<
\__/_//_/_/ /_/___/
`

// The portrait is rendered from a photo at runtime — see portrait.go.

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

type article struct {
	title, summary, link string
	body                 string // Markdown; falls back to a generated stub when empty
}

type model struct {
	page          page
	navIndex      int // index into homeNav()
	createIndex   int // creations list cursor
	reflIndex     int // reflections list cursor
	articleOpen   *article
	width, height int
	frame         int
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
	portrait    portraitStyle // "p" cycles photo / dither / ascii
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

// homeNav lists the landing-page sections in order. Reflections only appears
// once at least one article has a real body — an "under construction" stub
// reads as unfinished, so it stays hidden until there's something to read.
func homeNav() []string {
	nav := []string{"Creations"}
	if len(publishedArticles()) > 0 {
		nav = append(nav, "Reflections")
	}
	return append(nav, "Contacts", "Guestbook", "Console")
}

// publishedArticles returns the articles that have a body to read.
func publishedArticles() []article {
	var out []article
	for _, a := range articles {
		if strings.TrimSpace(a.body) != "" {
			out = append(out, a)
		}
	}
	return out
}

func indexOf(items []string, want string) int {
	for i, it := range items {
		if it == want {
			return i
		}
	}
	return 0
}

// articles back the Reflections section. Set `body` to Markdown to publish a
// full essay (it renders scrollable via glamour); without one, a stub is shown.
// The build notes below are drawn from each project's README; each project
// also has a playable demo under Creations.
var articles = []article{
	{
		title:   "Build notes: VimTex",
		summary: "A shared math scratchpad: Vim keys, live LaTeX, one buffer for the whole room.",
		link:    "https://github.com/chrisdco/VimTex",
		body: `# Build notes: VimTex

**Vim keybindings. Live LaTeX. Shared buffer. Zero setup.**

Open a room, type TeX the way you'd type in Vim, and watch it render as you go.
Share the link and everyone edits the same buffer in realtime. No accounts.

## How it's put together

- **Editor:** CodeMirror 6 with Replit's Vim mode, so motions and modes behave like Vim.
- **Math:** KaTeX renders a split preview or inline widgets. Bare commands work without dollar signs.
- **Collaboration:** a Yjs document over WebSockets gives a shared doc, live carets and a peer count. On Cloudflare each room is a Durable Object.
- **@vimothy:** mention it in room chat to rewrite an equation. Only the sender calls the model; the whole room sees the edit land in the doc.

## Rooms are deliberately short-lived

- Empty rooms on the Node server are garbage-collected after 30 idle minutes. On the public Cloudflare beta, rooms live 30 days.
- Sharing upgrades a room to capability links: an edit link or a view-only link. Stripping a view capability never grants edit.
- An optional PIN and an absolute TTL live under room settings.
- Checkpoints let anyone restore an earlier version for the whole room.

## Try it here

Creations → VimTex → enter. It's a tiny modal editor with a Unicode stand-in
for the KaTeX preview, and a simulated collaborator typing into the same buffer.
Edit around her caret: both edits survive.
`,
	},
	{
		title:   "Build notes: Incline",
		summary: "An offline-first strength coach that tells you the next weight and why.",
		link:    "https://github.com/chrisdco/incline",
		body: `# Build notes: Incline

> The offline coach that tells you the next weight/reps, shows *why*, and knows when to hold. Not another social logger.

Incline is a React Native + Expo app for logging strength training. It's
pre-alpha and built by one developer. The core loop (onboard, log, finish,
progress) works locally.

## Local first

- **SQLite on the device is the source of truth.** Every write goes through one mutate path; reads go through TanStack Query.
- **An outbox syncs to Supabase** (Postgres with row-level security, authorised by a Clerk JWT) when the network is there. A badge shows uploads still pending.
- Coaching suggestions are **recomputed from SQLite, never synced**: they're a function of your history, not data of their own.

Sync is implemented, but it hasn't yet been proven across multiple devices.
The README says so, and so does this note.

## Coaching as plain rules

The coach is pure TypeScript with no model keys in the app:

- **Plate-aware double progression:** work up a rep range at one weight, then add the smallest plates you actually own.
- **Reason codes:** every suggestion says why ("all sets at the top of the range", "missed reps", and so on).
- **Fatigue cues and deloads,** optional RPE, and a daily readiness check-in.

## Try it here

Creations → Incline → enter. Log three sets, read the "next time" call and its
reason, then press o to go offline and watch sets wait in the outbox.
`,
	},
	{
		title:   "Build notes: Buds",
		summary: "Live maps for small groups, where locations are never written to the database.",
		link:    "https://github.com/chrisdco/buds",
		body: `# Build notes: Buds

Create a room, share the six-character code, and see your buds move on a shared
map in real time. Converge on a destination, follow a leader, or keep a convoy
in formation. It's built for about 2–10 people per room.

## The privacy boundary is the architecture

**Location ticks are never written to the database.** They fan out client to
client over a private Supabase Realtime channel for each room. Postgres holds
only:

- rooms and membership,
- destinations,
- a low-frequency "last seen" snapshot, so late joiners aren't staring at an empty map.

## An entirely free stack

| Piece | Tech |
| --- | --- |
| App | Expo / React Native dev builds |
| Map | MapLibre + OpenFreeMap tiles (no API key) |
| Realtime, DB, auth | Supabase free tier: Broadcast/Presence, Postgres, anonymous auth |
| Routing | OpenRouteService, then OSRM, then a straight line |

Free Supabase projects pause after seven idle days, so a GitHub Action pings
the project twice a week.

## Try it here

Creations → Buds → enter. Walk to the ★ with two friends. The relayed-updates
counter climbs; the rows-in-Postgres counter doesn't move.
`,
	},
}

// bootFrames is how long (in 100ms ticks) the intro sequence plays before it
// auto-advances to the landing page.
const bootFrames = 26

func initialModel() model {
	return model{page: pageBoot, navIndex: indexOf(homeNav(), "Contacts")}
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

// postCooldown is the minimum gap between guestbook posts from one session.
const postCooldown = 4 * time.Second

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

// goGuestbook opens the live guestbook and refreshes its state.
func (m model) goGuestbook() (model, tea.Cmd) {
	m.page = pageGuestbook
	m.input = ""
	m.gbNote = ""
	if m.hub != nil {
		return m, hubSnapshotCmd(m.hub)
	}
	return m, nil
}

// postGuestbook submits the current draft, respecting a per-session cooldown and
// the hub's per-IP throttle; it surfaces a transient note when held back.
func (m model) postGuestbook() model {
	if strings.TrimSpace(m.input) == "" {
		m.input = ""
		return m
	}
	if time.Since(m.lastPost) < postCooldown {
		m.gbNote = "one sec — you're posting fast"
		return m
	}
	if m.hub != nil {
		if note := m.hub.post(m.remoteIP, m.guestName, m.input); note != "" {
			m.gbNote = note // the draft stays, so it can be fixed and resent
			return m
		}
	}
	m.lastPost = time.Now()
	m.input = ""
	m.gbNote = ""
	return m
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
		// Global: "t" cycles color palettes from any page — except where the
		// visitor is typing (guestbook, console), where it's just text.
		if msg.String() == "t" && m.page != pageGuestbook && m.page != pageConsole && m.page != pageDemo {
			m.themeIndex = (m.themeIndex + 1) % len(themes)
			if m.renderer != nil {
				m.styles = makeStyles(m.renderer, themes[m.themeIndex])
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
				if len([]rune(m.input)) < maxGuestLen {
					m.input += string(msg.Runes)
				}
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
		return m.snake.render(m.styles)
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

func (m model) viewGuestbook() string {
	out := m.styles.title.Render("Guestbook") + "\n" + m.styles.dim.Render("──────────────") + "\n\n"
	out += m.styles.name.Render("● ") + m.styles.body.Render(presenceLine(m.presence.count))
	if m.presence.visits > 0 {
		out += m.styles.dim.Render(fmt.Sprintf("   ·   %d visits all-time", m.presence.visits))
	}
	out += "\n\n"

	if len(m.presence.entries) == 0 {
		out += m.styles.dim.Render("No marks yet — be the first.") + "\n"
	} else {
		entries := m.presence.entries
		if len(entries) > 8 {
			entries = entries[len(entries)-8:]
		}
		for _, e := range entries {
			out += m.styles.name.Render(e.name) + m.styles.dim.Render(": ") + m.styles.body.Render(e.text) + "\n"
		}
	}

	out += "\n" + m.styles.dim.Render("leave a mark ") + m.styles.body.Render("› "+m.input) + m.styles.name.Render("▌") + "\n"
	if m.gbNote != "" {
		out += m.styles.dim.Render(m.gbNote) + "\n"
	}
	out += "\n" + m.styles.hint.Render("[type · enter to post · esc back]")
	return "\n" + out
}

// ── Views ─────────────────────────────────────────────────────────────────────
func (m model) renderAnimatedName() string {
	lines := strings.Split(strings.Trim(asciiName, "\n"), "\n")
	if len(lines) == 0 {
		return ""
	}

	// Get max width
	nameWidth := 0
	for _, l := range lines {
		if len(l) > nameWidth {
			nameWidth = len(l)
		}
	}

	// Reduce space as requested: margins are tighter
	marginX := 4
	marginY := 2
	canvasH := len(lines) + 2*marginY
	canvasW := nameWidth + 2*marginX
	grid := make([][]string, canvasH)
	for i := range grid {
		grid[i] = make([]string, canvasW)
		for j := range grid[i] {
			grid[i][j] = " "
		}
	}

	sparkles := []string{"✦", "✧", "⋆", "✧", "+", ".", "*"}

	// Shifting density: sinusoidally oscillate the "target" center
	centerX := float64(canvasW)/2.0 + math.Sin(float64(m.frame)*0.05)*float64(canvasW)*0.4
	centerY := float64(canvasH)/2.0 + math.Cos(float64(m.frame)*0.07)*float64(canvasH)*0.4

	// More sparkles
	numSparkles := 7
	for i := 0; i < numSparkles; i++ {
		// Deterministic but diverse seed
		t := m.frame / 5 // Sparkle positions shift slowly
		seed := int64(m.frame/3 + i*777)

		// Use a simple distribution: start with a base random pos
		// and pull it slightly towards the shifting center
		baseX := float64((seed * 43) % int64(canvasW))
		baseY := float64((seed * 37) % int64(canvasH))

		// Attraction to shifting center (0.3 factor for "random but biased" look)
		posX := baseX*0.7 + centerX*0.3
		posY := baseY*0.7 + centerY*0.3

		x := int(posX)
		y := int(posY)

		// Clip to canvas
		if x < 0 {
			x = 0
		} else if x >= canvasW {
			x = canvasW - 1
		}
		if y < 0 {
			y = 0
		} else if y >= canvasH {
			y = canvasH - 1
		}

		// Twinkle effect: only show if "phase" allows (prevents static clumps)
		phase := (int(seed) + m.frame) % 15
		if phase < 10 {
			// Don't place on the name's non-empty characters
			artX := x - marginX
			artY := y - marginY
			isName := false
			if artY >= 0 && artY < len(lines) && artX >= 0 && artX < len(lines[artY]) {
				if lines[artY][artX] != ' ' {
					isName = true
				}
			}

			if !isName {
				char := sparkles[(i+t)%len(sparkles)]
				grid[y][x] = m.styles.body.Render(char)
			}
		}
	}

	// Place the Name on top
	for y, line := range lines {
		for x, char := range line {
			if char != ' ' {
				grid[y+marginY][x+marginX] = m.styles.name.Render(string(char))
			}
		}
	}

	var result strings.Builder
	for y := range grid {
		for x := range grid[y] {
			result.WriteString(grid[y][x])
		}
		result.WriteString("\n")
	}

	return result.String()
}

func (m model) renderLink(text, url string) string {
	return fmt.Sprintf("\x1b]8;;%s\x1b\\%s\x1b]8;;\x1b\\", url, text)
}

func (m model) wrapText(text string, width int) string {
	words := strings.Fields(strings.TrimSpace(text))
	if len(words) == 0 {
		return ""
	}
	var res strings.Builder
	curr := 0
	for _, w := range words {
		if curr+len(w)+1 > width && curr != 0 {
			res.WriteString("\n")
			curr = 0
		}
		if curr > 0 {
			res.WriteString(" ")
			curr++
		}
		res.WriteString(w)
		curr += len(w)
	}
	return res.String()
}

func (m model) viewBoot() string {
	lines := []string{
		m.styles.dim.Render("▸ establishing secure channel…"),
		m.styles.dim.Render("▸ handshake ok · ") + m.styles.body.Render(m.clientHint),
		m.styles.body.Render("▸ "+m.greetWord+", ") + m.styles.name.Render(m.guestName),
		m.styles.dim.Render("▸ welcome to ") + m.styles.name.Render("chris") + m.styles.dim.Render("'s terminal"),
	}
	shown := m.frame / 4
	var b strings.Builder
	b.WriteString("\n\n")
	for i, l := range lines {
		if i <= shown {
			b.WriteString("  " + l + "\n")
		}
	}
	if shown >= len(lines) {
		b.WriteString("\n  " + m.styles.hint.Render("press any key…"))
	}
	return b.String()
}

func (m model) viewHome() string {
	// Limit width of bio text to avoid stretching
	maxWidth := 55
	if m.width > 0 && m.width-4 < maxWidth {
		maxWidth = m.width - 4
	}

	name := m.renderAnimatedName()
	bio1 := m.styles.body.Render(m.wrapText(bioLead, maxWidth))
	bio2 := m.styles.body.Render("\n" + m.wrapText(bioWork, maxWidth))
	bio3 := m.styles.dim.Render(m.wrapText(bioEdu, maxWidth))
	bio4 := m.styles.dim.Render("\n" + m.wrapText(bioFocus, maxWidth))
	bio5 := m.styles.dim.Render("Explore the directories below ↓")

	nav := ""
	for i, item := range homeNav() {
		if i == m.navIndex {
			nav += m.styles.selected.String() + m.styles.name.Render(item) + "   "
		} else {
			nav += "  " + m.styles.body.Render(item) + "   "
		}
	}

	cols := []string{bio1, bio2, bio3, bio4, bio5, "\n" + nav}
	if m.presence.count > 1 {
		cols = append(cols, m.styles.dim.Render(fmt.Sprintf("● %d exploring now", m.presence.count)))
	}
	bio := lipgloss.JoinVertical(lipgloss.Left, cols...)
	hint := m.styles.hint.Render("\n[← → / tab · enter to open · / console · p portrait · t theme · q quit]")

	// The animated name is a header of its own: it redraws every tick, and
	// keeping the portrait off those lines means the (byte-heavy) photo is
	// sent once instead of 10× a second.
	if rows := m.portraitRows(lipgloss.Height(name), lipgloss.Width(bio)); rows > 0 {
		left := renderPortrait(m.portrait, rows, m.colorProfile(), parseHex(string(themes[m.themeIndex].fg)))
		gutter := lipgloss.Width(left) + 3
		// Indent the name over the bio column so "chris / is a software
		// engineer…" reads as one sentence.
		header := lipgloss.NewStyle().PaddingLeft(gutter - 4).Render(name)
		content := lipgloss.JoinHorizontal(lipgloss.Top, left, "   ", bio)
		return lipgloss.JoinVertical(lipgloss.Left, header, content, hint)
	}
	// Narrow or short terminals: drop the portrait and stack the content.
	return lipgloss.JoinVertical(lipgloss.Left, "\n"+name, bio, hint)
}

// portraitRows sizes the portrait to the space left beside the bio, or returns
// 0 when the terminal is too small to show it well.
func (m model) portraitRows(headerH, bioW int) int {
	if m.width == 0 || m.height == 0 {
		return 0
	}
	rows := m.height - headerH - 4 // hint + breathing room
	if rows > 24 {
		rows = 24
	}
	// Shrink to fit the width (portrait + gutter + bio).
	for rows >= 12 {
		if c, _ := portraitSize(rows); c+3+bioW <= m.width-2 {
			return rows
		}
		rows--
	}
	return 0
}

func (m model) colorProfile() termenv.Profile {
	if m.renderer == nil {
		return termenv.Ascii
	}
	return m.renderer.ColorProfile()
}

func (m model) viewReflections() string {
	out := m.styles.title.Render("Reflections") + "\n" + m.styles.dim.Render("──────────────") + "\n\n"
	out += m.styles.dim.Render("technology") + "\n"
	for i, a := range publishedArticles() {
		prefix := "    "
		title := m.styles.body.Render(a.title)
		if i == m.reflIndex {
			prefix = m.styles.selected.String()
			title = m.styles.name.Render(a.title)
		}
		out += prefix + title + "\n"
	}
	out += "\n" + m.styles.hint.Render("[↑ ↓ to select · enter to open · esc back]")
	return "\n" + out
}

func (m model) viewContacts() string {
	out := m.styles.title.Render("Contacts") + "\n" + m.styles.dim.Render("──────────────") + "\n\n"
	for _, c := range contacts {
		clickableLink := m.renderLink(m.styles.body.Render(c.display), c.url)
		out += m.styles.name.Render(c.short+" ") + "  " + clickableLink + "\n\n"
	}
	out += m.styles.hint.Render("[esc] back")
	return "\n" + out
}

func (m model) viewCreations() string {
	out := m.styles.title.Render("Creations") + "\n" + m.styles.dim.Render("──────────────") + "\n\n"
	maxWidth := clamp(m.width-6, 30, 72)
	for i, c := range creations {
		prefix, name := "    ", m.styles.body.Render(c.name)
		if i == m.createIndex {
			prefix, name = m.styles.selected.String(), m.styles.name.Render(c.name)
		}
		tag := ""
		if c.demo != demoNone {
			tag = m.styles.name.Render("  ▶ play")
		}
		out += prefix + name + m.styles.dim.Render("  "+c.tech) + tag + "\n"
	}
	if m.createIndex < len(creations) {
		c := creations[m.createIndex]
		out += "\n" + m.styles.body.Render(m.wrapText(c.summary, maxWidth)) + "\n"
		out += m.renderLink(m.styles.dim.Render(strings.TrimPrefix(c.url, "https://")), c.url) + "\n"
	}
	if recent := recentRepos(); len(recent) > 0 {
		out += "\n" + m.styles.dim.Render("recently pushed: "+strings.Join(recent, " · ")) + "\n"
	}
	hint := "[↑ ↓ to browse · esc back]"
	if m.createIndex < len(creations) && creations[m.createIndex].demo != demoNone {
		hint = "[↑ ↓ to browse · enter to play the demo · esc back]"
	}
	out += "\n" + m.styles.hint.Render(hint)
	return "\n" + out
}

// openArticle renders an article's Markdown into a scrollable viewport sized to
// the terminal.
func (m model) openArticle(a article) model {
	w := m.width - 4
	if w < 20 {
		w = 20
	}
	h := m.height - 6
	if h < 5 {
		h = 5
	}
	vp := viewport.New(w, h)
	vp.SetContent(renderMarkdown(articleMarkdown(a), w))
	m.viewport = vp
	m.articleOpen = &a
	m.page = pageArticle
	return m
}

// articleMarkdown returns the article body, or a generated stub built from its
// title/summary when no body has been written yet.
func articleMarkdown(a article) string {
	if strings.TrimSpace(a.body) != "" {
		return a.body
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", a.title)
	if a.summary != "" {
		fmt.Fprintf(&b, "> %s\n\n", a.summary)
	}
	b.WriteString("---\n\n")
	b.WriteString("*This piece is being written.* When it's ready it renders right here — ")
	b.WriteString("Markdown styled for the terminal:\n\n")
	b.WriteString("- **bold**, *italic*, and `inline code`\n")
	b.WriteString("- lists, quotes, and headings\n")
	b.WriteString("- links your terminal can open\n\n")
	if a.link != "" {
		fmt.Fprintf(&b, "[Read the original](%s)\n", a.link)
	} else {
		b.WriteString("_Check back soon._\n")
	}
	return b.String()
}

// renderMarkdown turns Markdown into styled terminal output, wrapped to width.
// On any failure it falls back to the raw Markdown.
func renderMarkdown(md string, width int) string {
	r, err := glamour.NewTermRenderer(
		glamour.WithStandardStyle("dark"),
		glamour.WithWordWrap(width),
	)
	if err != nil {
		return md
	}
	out, err := r.Render(md)
	if err != nil {
		return md
	}
	return out
}

func (m model) viewArticle() string {
	if m.articleOpen == nil {
		return ""
	}
	header := m.styles.title.Render("Reflections") + m.styles.dim.Render("  ·  "+m.articleOpen.title) + "\n"
	footer := m.styles.hint.Render("[↑ ↓ / pgup pgdn to scroll · esc back]") +
		m.styles.dim.Render(fmt.Sprintf("   %.0f%%", m.viewport.ScrollPercent()*100))
	return "\n" + header + m.viewport.View() + "\n" + footer
}

const totalSecrets = 2

func (m model) secretsFound() int {
	n := 0
	if m.foundSnake {
		n++
	}
	if m.foundKonami {
		n++
	}
	return n
}

func mark(found bool) string {
	if found {
		return "✓"
	}
	return "·"
}

func (m model) viewSecret() string {
	out := m.styles.title.Render("✦ secret unlocked ✦") + "\n" + m.styles.dim.Render("──────────────") + "\n\n"
	out += m.styles.body.Render("You entered the Konami code. Nicely done.") + "\n\n"
	out += m.styles.name.Render(fmt.Sprintf("secrets found: %d/%d", m.secretsFound(), totalSecrets)) + "\n"
	out += m.styles.dim.Render(fmt.Sprintf("  %s konami   %s snake (type it on the home screen)",
		mark(m.foundKonami), mark(m.foundSnake))) + "\n\n"
	out += m.styles.dim.Render("Curiosity is the best debugger.") + "\n\n"
	out += m.styles.hint.Render("[esc] back")
	return "\n" + out
}

// ── Easter eggs ───────────────────────────────────────────────────────────────
// Two hidden surprises live on the landing page, each triggered by typing a
// secret key sequence (nothing is advertised in the UI):
//   - the Konami code (↑ ↑ ↓ ↓ ← → ← → b a) opens a hidden message screen
//   - typing "snake" launches a small playable Snake game

var (
	konamiCode = []string{"up", "up", "down", "down", "left", "right", "left", "right", "b", "a"}
	snakeCode  = []string{"s", "n", "a", "k", "e"}
)

// endsWith reports whether the tail of log matches seq exactly.
func endsWith(log, seq []string) bool {
	if len(log) < len(seq) {
		return false
	}
	tail := log[len(log)-len(seq):]
	for i := range seq {
		if tail[i] != seq[i] {
			return false
		}
	}
	return true
}

type snakeTickMsg struct {
	epoch int
}

func snakeTick(epoch int) tea.Cmd {
	return tea.Tick(110*time.Millisecond, func(_ time.Time) tea.Msg {
		return snakeTickMsg{epoch: epoch}
	})
}

// startSnake initialises a fresh game sized to the terminal and starts its loop
// under a new epoch (which also retires any landing-page animation loop).
func (m model) startSnake() (model, tea.Cmd) {
	m.snake = newSnake(clamp(m.width-8, 16, 40), clamp(m.height-9, 8, 18))
	m.page = pageSnake
	m.tickEpoch++
	return m, snakeTick(m.tickEpoch)
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

type point struct{ x, y int }

type snakeState struct {
	w, h    int
	body    []point // body[0] is the head
	dir     point
	pendDir point // direction applied at the next step (buffered input)
	food    point
	score   int
	dead    bool
}

func newSnake(w, h int) *snakeState {
	cx, cy := w/2, h/2
	s := &snakeState{
		w:       w,
		h:       h,
		dir:     point{1, 0},
		pendDir: point{1, 0},
		body:    []point{{cx, cy}, {cx - 1, cy}, {cx - 2, cy}},
	}
	s.placeFood()
	return s
}

func (s *snakeState) placeFood() {
	for {
		f := point{rand.Intn(s.w), rand.Intn(s.h)}
		onSnake := false
		for _, p := range s.body {
			if p == f {
				onSnake = true
				break
			}
		}
		if !onSnake {
			s.food = f
			return
		}
	}
}

// turn buffers a direction change, ignoring 180° reversals into the snake.
func (s *snakeState) turn(d point) {
	if d.x == -s.dir.x && d.y == -s.dir.y {
		return
	}
	s.pendDir = d
}

func (s *snakeState) step() {
	if s.dead {
		return
	}
	s.dir = s.pendDir
	head := s.body[0]
	next := point{head.x + s.dir.x, head.y + s.dir.y}

	// Wall collision.
	if next.x < 0 || next.x >= s.w || next.y < 0 || next.y >= s.h {
		s.dead = true
		return
	}
	// Self collision (the tail tip is about to move out of the way).
	for i, p := range s.body {
		if i == len(s.body)-1 {
			continue
		}
		if p == next {
			s.dead = true
			return
		}
	}

	s.body = append([]point{next}, s.body...)
	if next == s.food {
		s.score++
		s.placeFood()
	} else {
		s.body = s.body[:len(s.body)-1]
	}
}

func (s *snakeState) render(st styles) string {
	grid := make([][]rune, s.h)
	for y := range grid {
		grid[y] = make([]rune, s.w)
		for x := range grid[y] {
			grid[y][x] = ' '
		}
	}
	grid[s.food.y][s.food.x] = '◆'
	for i, p := range s.body {
		if i == 0 {
			grid[p.y][p.x] = '█'
		} else {
			grid[p.y][p.x] = '▓'
		}
	}

	var b strings.Builder
	b.WriteString(st.title.Render("snake") + "  " + st.dim.Render(fmt.Sprintf("score %d", s.score)) + "\n")
	b.WriteString(st.dim.Render("┌"+strings.Repeat("─", s.w)+"┐") + "\n")
	for y := range grid {
		b.WriteString(st.dim.Render("│") + st.name.Render(string(grid[y])) + st.dim.Render("│") + "\n")
	}
	b.WriteString(st.dim.Render("└"+strings.Repeat("─", s.w)+"┘") + "\n")
	if s.dead {
		b.WriteString("\n" + st.name.Render("game over") + st.dim.Render(fmt.Sprintf("  ·  final score %d  ·  [r] restart  ·  [esc] back", s.score)))
	} else {
		b.WriteString("\n" + st.hint.Render("[← ↑ → ↓ / hjkl] move  ·  [esc] back  ·  [q] quit"))
	}
	return "\n" + b.String()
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
	case h < 21:
		return "Good evening"
	default:
		return "Good night"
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
// caps the length in runes.
func cleanText(s string, max int) string {
	var b strings.Builder
	n := 0
	for _, r := range strings.TrimSpace(s) {
		if n >= max {
			break
		}
		if unicode.IsControl(r) || r == '­' || (r >= 0x200b && r <= 0x200f) || (r >= 0x202a && r <= 0x202e) {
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

	opts := []ssh.Option{
		wish.WithAddress(fmt.Sprintf("%s:%s", host, p)),
		wish.WithHostKeyPath(".ssh/term_info_ed25519"),
		wish.WithIdleTimeout(idleTimeout),
		wish.WithMaxTimeout(maxTimeout),
		withSFTP(assetFS), // read-only SFTP so modern `scp`/`sftp` work
	}
	if admin != nil {
		// Still open to everyone, but now the server learns which key a client used.
		opts = append(opts, withOpenAuth()...)
	}
	opts = append(opts,
		wish.WithMiddleware(
			// Innermost: the interactive TUI (PTY + no command). teaMiddleware
			// builds the per-session model and registers it with the hub.
			teaMiddleware(h),
			cliMiddleware,             // `ssh host <cmd>` and pipes → plaintext
			adminMiddleware(h, admin), // `ssh host admin …`, admin key only
			scp.Middleware(scp.NewFSReadHandler(assetFS), nil), // `scp host:file .` downloads (read-only)
			rateLimitMiddleware(connLimiter, sharedLimiter),    // reject IPs that connect too often
			lm.Middleware(), // logging (outermost)
		),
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
			fmt.Println(err)
		}
	}()
	<-done

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil && err != ssh.ErrServerClosed {
		fmt.Println("could not shut down gracefully:", err)
	}
}
