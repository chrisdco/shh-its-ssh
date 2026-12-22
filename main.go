package main

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/glamour/ansi"
	glamourstyles "github.com/charmbracelet/glamour/styles"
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
	name                  string
	accent, fg, dim, rule lipgloss.Color
	ansi                  lipgloss.Color // accent on 16-color terminals
}

// themes[0] is the default; "t" cycles them. The dim and rule colors are exact
// xterm-256 colors, so they look the same with and without truecolor. Dim text
// keeps a contrast of about 5:1 on a dark background.
var themes = []theme{
	{"teal", "#4ec9b0", "#d4d4d4", "#5f8787", "#5f5f5f", "6"},
	{"amber", "#e3b341", "#e6dcc8", "#87875f", "#5f5f5f", "3"},
	{"synthwave", "#ff6ac1", "#d7c6ff", "#8787af", "#5f5f87", "5"},
	{"mono", "#eeeeee", "#bcbcbc", "#8a8a8a", "#5f5f5f", "15"},
}

type styles struct {
	name, body, dim, rule lipgloss.Style
}

func makeStyles(r *lipgloss.Renderer, t theme) styles {
	t = t.on(r.ColorProfile())
	return styles{
		name: r.NewStyle().Foreground(t.accent).Bold(true),
		body: r.NewStyle().Foreground(t.fg),
		dim:  r.NewStyle().Foreground(t.dim),
		rule: r.NewStyle().Foreground(t.rule),
	}
}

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

Open a room, type TeX the way you'd type in Vim, and watch it render as you go. Share the link and everyone edits the same buffer in realtime. No accounts.

It began as a fork of [Bosco Chanam's VimTex](https://github.com/boscochanam/VimTex), a scratchpad for one. This version adds the rooms, the history and the AI edits.

## How it's put together

- **Editor:** CodeMirror 6 with Replit's Vim mode, so motions and modes behave like Vim.
- **Math:** KaTeX renders a split preview or inline widgets. Bare commands work without dollar signs.
- **Collaboration:** a Yjs document over WebSockets gives a shared doc, live carets and a peer count. On Cloudflare each room is a Durable Object.
- **@vimothy:** mention it in room chat to rewrite an equation. Only the sender calls the model; the whole room sees the edit land in the doc.

## Rooms are deliberately short-lived

- Empty rooms on the Node server are garbage-collected after 30 idle minutes. On the Cloudflare backend, rooms live 30 days.
- Sharing upgrades a room to capability links: an edit link or a view-only link. Stripping a view capability never grants edit.
- An optional PIN and an absolute TTL live under room settings.
- Checkpoints let anyone restore an earlier version for the whole room.

## Try it here

Creations → VimTex → enter. It's a tiny modal editor with a Unicode stand-in for the KaTeX preview, and a simulated collaborator typing into the same buffer. Edit around her caret: both edits survive.
`,
	},
	{
		title:   "Build notes: Incline",
		summary: "An offline-first strength coach that tells you the next weight and why.",
		link:    "https://github.com/chrisdco/incline",
		body: `# Build notes: Incline

> The offline coach that tells you the next weight/reps, shows *why*, and knows when to hold. Not another social logger.

Incline is a React Native + Expo app for logging strength training, built by one developer. It's in alpha on Android, by invitation, with a web companion for reading and reviewing on the same account.

## Local first

- **SQLite on the device is the source of truth.** Every write goes through one mutate path; reads go through TanStack Query.
- **An outbox syncs to Supabase** (Postgres with row-level security, authorised by a Clerk JWT) when the network is there. A badge shows uploads still pending.
- Coaching suggestions are **recomputed from SQLite, never synced**: they're a function of your history, not data of their own.

Sync is built and tested, but it still needs proving across several real phones at once. The README says so, and so does this note.

## Coaching as plain rules

The coach is pure TypeScript with no model keys in the app:

- **Plate-aware double progression:** work up a rep range at one weight, then add the smallest plates you actually own.
- **Reason codes:** every suggestion says why ("all sets at the top of the range", "missed reps", and so on).
- **Fatigue cues and deloads,** optional RPE, and a daily readiness check-in.

## Try it here

Creations → Incline → enter. Log three sets, read the "next time" call and its reason, then press o to go offline and watch sets wait in the outbox.
`,
	},
	{
		title:   "Build notes: Buds",
		summary: "Live maps for small groups, where your steps are never written to the database.",
		link:    "https://github.com/chrisdco/buds",
		body: `# Build notes: Buds

Create a room, share the six-character code, and see your buds move on a shared map in real time. Converge on a destination, follow a leader, or keep a convoy in formation. It's built for about 2–10 people per room.

## The privacy boundary is the architecture

**The steps along the way are never written to the database.** Location ticks fan out client to client over a private Supabase Realtime channel for each room.

What Postgres does keep about where you are is one low-frequency "last seen" spot per person, overwritten each time, so late joiners aren't staring at an empty map. It is cleared shortly after the trip ends or you leave.

Your own path, for the recap at the end, stays on your phone. Other people's paths are never kept.

## An entirely free stack

| Piece | Tech |
| --- | --- |
| App | Expo / React Native dev builds |
| Map | MapLibre + OpenFreeMap tiles (no API key) |
| Realtime, DB, auth | Supabase free tier: Broadcast/Presence, Postgres, anonymous auth |
| Routing | OpenRouteService, then OSRM, then a straight line, behind a shared cache |

Free Supabase projects pause after seven idle days, so a GitHub Action pings the project twice a week.

## Try it here

Creations → Buds → enter. Walk to the ★ with two friends. The relayed-updates counter climbs while Postgres keeps just one last-seen spot for each of you.
`,
	},
}

// bootFrames is how long (in 100ms ticks) the intro sequence plays before it
// auto-advances to the landing page.
const bootFrames = 26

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

func (m model) viewGuestbook() string {
	status := m.styles.name.Render("● ") + m.styles.body.Render(presenceLine(m.presence.count))
	if v := m.presence.visits; v > 0 {
		noun := "visits"
		if v == 1 {
			noun = "visit"
		}
		status += m.styles.dim.Render(fmt.Sprintf(", %d %s all-time", v, noun))
	}
	head := m.header("Guestbook", "a shared wall, live") + status + "\n\n"

	// The prompt: a placeholder until there's a draft, then the draft's tail so
	// the cursor never runs off the edge.
	prompt := m.styles.name.Render("› ")
	switch {
	case m.input == "":
		prompt += m.styles.name.Render("▌") + m.styles.dim.Render(" leave a mark, up to "+fmt.Sprint(maxGuestLen)+" characters")
	default:
		draft := []rune(m.input)
		for lipgloss.Width(string(draft)) > m.prose()-4 {
			draft = draft[1:]
		}
		prompt += m.styles.body.Render(string(draft)) + m.styles.name.Render("▌")
	}
	foot := prompt + "\n"
	switch {
	case m.gbNote != "":
		foot += m.styles.dim.Render("  " + m.gbNote)
	case m.input == "":
		foot += m.styles.dim.Render("  signing as " + m.guestName)
	default:
		foot += m.styles.dim.Render(fmt.Sprintf("  signing as %s, %d/%d", m.guestName, len([]rune(m.input)), maxGuestLen))
	}
	esc := "back"
	if m.input != "" {
		esc = "clear"
	}
	foot += "\n\n" + m.hints("enter", "post", "esc", esc)

	if len(m.presence.entries) == 0 {
		return m.screen(head, m.styles.body.Render("The wall is empty.")+"\n"+
			m.styles.dim.Render("Say hello and leave the first mark."), foot)
	}

	// Newest at the bottom, as many whole marks as fit.
	room := 16
	if m.height > 0 {
		room = max(2, m.height-strings.Count(head, "\n")-lipgloss.Height(foot)-2)
	}
	entries := m.presence.entries
	var lines []string
	shown := 0
	for i := len(entries) - 1; i >= 0; i-- {
		mark := m.guestMark(entries[i])
		if len(lines)+len(mark) > room {
			break
		}
		lines = append(mark, lines...)
		shown++
	}
	if hidden := len(entries) - shown; hidden > 0 {
		lines = append([]string{m.styles.dim.Render(fmt.Sprintf("%d earlier", hidden))}, lines...)
	}
	return m.screen(head, strings.Join(lines, "\n"), foot)
}

// guestMark lays out one guestbook entry: the name, then the text wrapped in a
// hanging column.
func (m model) guestMark(e guestEntry) []string {
	const nameW = 14
	name := truncate(e.name, nameW)
	var lines []string
	for i, l := range strings.Split(m.wrapText(e.text, m.prose()-nameW-2), "\n") {
		label := strings.Repeat(" ", nameW)
		if i == 0 {
			label = pad(name, nameW)
		}
		lines = append(lines, m.styles.name.Render(label)+"  "+m.styles.body.Render(l))
	}
	return lines
}

// ── Views ─────────────────────────────────────────────────────────────────────
func (m model) renderLink(text, url string) string {
	if url == "" {
		return text
	}
	return fmt.Sprintf("\x1b]8;;%s\x1b\\%s\x1b]8;;\x1b\\", url, text)
}

func (m model) wrapText(text string, width int) string {
	var res strings.Builder
	curr := 0
	for _, w := range strings.Fields(text) {
		// Break words that could never fit (long URLs, a held-down key).
		for lipgloss.Width(w) > width {
			if curr > 0 {
				res.WriteString("\n")
				curr = 0
			}
			rs := []rune(w)
			n := len(rs)
			for n > 1 && lipgloss.Width(string(rs[:n])) > width {
				n--
			}
			res.WriteString(string(rs[:n]))
			w = string(rs[n:])
			curr = width
		}
		if w == "" {
			continue
		}
		if curr > 0 && curr+1+lipgloss.Width(w) > width {
			res.WriteString("\n")
			curr = 0
		}
		if curr > 0 {
			res.WriteString(" ")
			curr++
		}
		res.WriteString(w)
		curr += lipgloss.Width(w)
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
			b.WriteString(l + "\n")
		}
	}
	if shown >= len(lines) {
		b.WriteString("\n" + m.styles.dim.Render("press any key…"))
	}
	return b.String()
}

func (m model) viewHome() string {
	nav := m.homeTabs()
	if m.presence.count > 1 {
		nav += "\n\n" + m.styles.name.Render("● ") + m.styles.dim.Render(fmt.Sprintf("%d exploring now", m.presence.count))
	}
	foot := func(keys ...string) string {
		keys = append([]string{"← →", "move", "enter", "open", "/", "console", "t", "theme"}, keys...)
		return "\n\n" + nav + "\n\n" + m.hints(append(keys, "q", "quit")...)
	}
	room := func(foot string) int { return m.height - lipgloss.Height(foot) + 1 } // rows above the tabs

	plain := foot()
	if face, cols := m.homePortrait(room(plain)); face != "" {
		text := m
		text.width -= cols + portraitGutter
		gutter := strings.Repeat(" ", portraitGutter)
		return lipgloss.JoinHorizontal(lipgloss.Top, face, gutter, text.homeIntro(room(plain), false)) + plain
	}
	if on := m; m.portrait == portraitOff {
		on.portrait = portraitStars
		if face, _ := on.homePortrait(room(plain)); face != "" {
			plain = foot("p", "portrait") // the switcher is hidden with the face
		}
	}
	return m.homeIntro(room(plain), true) + plain
}

// homeIntro is the sky and the bio. Short windows keep the name and the first
// line, and give up the rest of the bio from the bottom.
func (m model) homeIntro(room int, moon bool) string {
	w := m.prose()
	bio := []string{
		m.styles.body.Render(m.wrapText(bioLead, w)),
		m.styles.body.Render(m.wrapText(bioWork, w)),
		m.styles.dim.Render(m.wrapText(bioEdu+" "+bioFocus, w)),
	}
	sky := m.renderSky(moon)
	for {
		intro := sky + "\n\n" + strings.Join(bio, "\n\n")
		if m.height <= 0 || len(bio) == 1 || lipgloss.Height(intro) <= room {
			return intro
		}
		bio = bio[:len(bio)-1]
	}
}

// homeTabs lays out the sections on one line, or two when the window is narrow.
func (m model) homeTabs() string {
	nav := homeNav()
	gap, total := 3, 0
	for _, item := range nav {
		total += 2 + len(item)
	}
	if m.width > 0 && total+gap*(len(nav)-1) > m.width {
		gap = 0
	}
	var b strings.Builder
	col := 0
	for i, item := range nav {
		if m.width > 0 && col > 0 && col+gap+2+len(item) > m.width {
			b.WriteString("\n")
			col = 0
		}
		if col > 0 {
			b.WriteString(strings.Repeat(" ", gap))
			col += gap
		}
		b.WriteString(m.marker(i == m.navIndex) + m.item(item, i == m.navIndex))
		col += 2 + len(item)
	}
	return b.String()
}

const (
	portraitGutter = 4
	portraitText   = 40 // narrowest the bio gets beside the portrait
	portraitMin    = 16 // rows below which a face stops being readable
	portraitMax    = 22
)

// homePortrait renders the portrait for the left of the home page, with its
// switcher underneath, and returns its width. It returns "" when the portrait is
// off or the window is too small to show it well.
func (m model) homePortrait(room int) (string, int) {
	if m.portrait == portraitOff || m.width == 0 || m.height == 0 {
		return "", 0
	}
	for rows := min(room-2, portraitMax); rows >= portraitMin; rows-- {
		if cols, _ := portraitSize(rows); cols+portraitGutter+portraitText <= m.width {
			face := renderPortrait(m.portrait, rows, m.colorProfile(), parseHex(string(themes[m.themeIndex].fg)))
			return face + "\n\n" + lipgloss.PlaceHorizontal(cols, lipgloss.Center, m.portraitSwitcher()), cols
		}
	}
	return "", 0
}

// portraitSwitcher names the styles, with the current one lit.
func (m model) portraitSwitcher() string {
	out := m.styles.body.Render("p")
	for st := portraitStars; st < numPortraitStyles; st++ {
		if st == m.portrait {
			out += "  " + m.styles.name.Render(st.String())
		} else {
			out += "  " + m.styles.dim.Render(st.String())
		}
	}
	return out
}

func (m model) colorProfile() termenv.Profile {
	if m.renderer == nil {
		return termenv.Ascii
	}
	return m.renderer.ColorProfile()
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

// openArticle renders an article's Markdown into a scrollable viewport sized to
// the terminal.
func (m model) openArticle(a article) model {
	c := m.canvas()
	vp := viewport.New(max(c.width, 20), max(m.height-7, 5))
	body := articleMarkdown(a)
	// The page header already shows the title.
	if first, rest, ok := strings.Cut(body, "\n"); ok && strings.HasPrefix(first, "# ") {
		body = strings.TrimLeft(rest, "\n")
	}
	vp.SetContent(strings.Trim(renderMarkdown(body, c.prose(), m.theme(), m.colorProfile()), "\n"))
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
func renderMarkdown(md string, width int, t theme, p termenv.Profile) string {
	r, err := glamour.NewTermRenderer(
		glamour.WithStyles(articleStyle(t)),
		glamour.WithColorProfile(p),
		glamour.WithWordWrap(width),
	)
	if err != nil {
		return md
	}
	out, err := r.Render(holdHyphens(md))
	if err != nil {
		return md
	}
	return strings.ReplaceAll(out, heldHyphen, "-")
}

// heldHyphen stands in for "-" inside words while glamour wraps. Its wrapper
// doesn't count a hyphen it could break at, so the line runs one column over
// and the next pass leaves its last word on a line of its own.
const heldHyphen = "\u2011"

var wordHyphen = regexp.MustCompile(`(\pL|\pN)-(\pL)`)

func holdHyphens(md string) string {
	lines := strings.Split(md, "\n")
	for i, l := range lines {
		if !strings.Contains(l, "://") { // leave addresses as they are
			lines[i] = wordHyphen.ReplaceAllString(l, "${1}"+heldHyphen+"${2}")
		}
	}
	return strings.Join(lines, "\n")
}

// articleStyle is glamour's dark style in the theme's own colors, without the
// filled title bar and heading marks.
func articleStyle(t theme) ansi.StyleConfig {
	str := func(c lipgloss.Color) *string { s := string(c); return &s }
	yes, none := true, uint(0)
	s := glamourstyles.DarkStyleConfig
	s.Document.Margin = &none
	s.Document.Color = str(t.fg)
	s.Heading.Color = str(t.accent)
	s.H1 = ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: str(t.accent), Bold: &yes}}
	s.H2 = ansi.StyleBlock{}
	s.H3 = ansi.StyleBlock{}
	s.BlockQuote.Color = str(t.dim)
	s.HorizontalRule.Color = str(t.rule)
	s.Link = ansi.StylePrimitive{Color: str(t.dim), Underline: &yes}
	s.LinkText = ansi.StylePrimitive{Color: str(t.accent)}
	s.Code = ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: str(t.accent)}}
	return s
}

func (m model) viewArticle() string {
	if m.articleOpen == nil {
		return ""
	}
	foot := m.hints("↑ ↓", "scroll", "space", "page down", "esc", "back") +
		m.styles.dim.Render(fmt.Sprintf("   %.0f%%", m.viewport.ScrollPercent()*100))
	return m.header(m.articleOpen.title, "Reflections") + m.viewport.View() + "\n\n" + foot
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
	body := m.styles.body.Render("You entered the Konami code. Nicely done.") + "\n\n"
	body += m.styles.name.Render(fmt.Sprintf("secrets found: %d/%d", m.secretsFound(), totalSecrets)) + "\n"
	body += m.styles.dim.Render(fmt.Sprintf("%s konami   %s snake (type it on the home screen)",
		mark(m.foundKonami), mark(m.foundSnake))) + "\n\n"
	body += m.styles.dim.Render("Curiosity is the best debugger.")
	return m.screen(m.header("✦ secret unlocked ✦", ""), body, m.hints("esc", "back"))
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

func (m model) viewSnake() string {
	s, st := m.snake, m.styles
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
	b.WriteString("\n" + st.name.Render("Snake") + st.dim.Render(fmt.Sprintf("  score %d", s.score)) + "\n")
	b.WriteString(st.dim.Render("┌"+strings.Repeat("─", s.w)+"┐") + "\n")
	for y := range grid {
		b.WriteString(st.dim.Render("│") + st.name.Render(string(grid[y])) + st.dim.Render("│") + "\n")
	}
	b.WriteString(st.dim.Render("└"+strings.Repeat("─", s.w)+"┘") + "\n")
	if s.dead {
		b.WriteString("\n" + st.name.Render("game over") + "  " + m.hints("r", "restart", "esc", "back"))
	} else {
		b.WriteString("\n" + m.hints("← ↑ → ↓", "move", "esc", "back", "q", "quit"))
	}
	return b.String()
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
