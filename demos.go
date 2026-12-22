package main

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ── Playable demos ────────────────────────────────────────────────────────────
// Each featured project gets a small, honest simulation of the idea that makes
// it interesting — not a screenshot:
//
//   - VimTex:  a modal (Vim) editor with a live LaTeX preview, while a second
//     "collaborator" types into the same buffer; both edits survive.
//   - Incline: log sets, get a double-progression suggestion with a reason;
//     go offline and watch sets queue in the outbox until you reconnect.
//   - Buds:    walk to a meeting point with two friends; location updates are
//     relayed, and Postgres keeps only one last-seen spot per person.
//
// VimTex and Buds animate, so they run a demoTick loop gated by tickEpoch like
// every other animated page.

type demoKind int

const (
	demoNone demoKind = iota
	demoVimTex
	demoIncline
	demoBuds
)

type demoTickMsg struct{ epoch int }

const demoTickEvery = 200 * time.Millisecond

func demoTick(epoch int) tea.Cmd {
	return tea.Tick(demoTickEvery, func(time.Time) tea.Msg { return demoTickMsg{epoch} })
}

// demoByName finds a demo by project name (case-insensitive prefix).
func demoByName(name string) demoKind {
	if c, ok := findCreation(name); ok {
		return c.demo
	}
	return demoNone
}

// demoNames lists the projects that have a demo, for help text.
func demoNames() string {
	var names []string
	for _, c := range creations {
		if c.demo != demoNone {
			names = append(names, c.name)
		}
	}
	return strings.Join(names, ", ")
}

func (m model) startDemo(k demoKind) (model, tea.Cmd) {
	switch k {
	case demoVimTex:
		m.vim = newVimDemo()
	case demoIncline:
		m.lift = newLiftDemo()
	case demoBuds:
		m.buds = newBudsDemo()
	default:
		return m, nil
	}
	m.demo = k
	m.page = pageDemo
	m.tickEpoch++ // retire any other animation loop
	if k == demoIncline {
		return m, nil // turn-based: nothing to animate
	}
	return m, demoTick(m.tickEpoch)
}

// leaveDemo returns to Creations.
func (m model) leaveDemo() (model, tea.Cmd) {
	m.page = pageCreations
	m.tickEpoch++
	m.vim, m.lift, m.buds = nil, nil, nil
	return m, nil
}

func (m model) stepDemo(msg demoTickMsg) (model, tea.Cmd) {
	if msg.epoch != m.tickEpoch || m.page != pageDemo {
		return m, nil
	}
	switch {
	case m.demo == demoVimTex && m.vim != nil:
		m.vim.tick()
	case m.demo == demoBuds && m.buds != nil:
		m.buds.tick()
	default:
		return m, nil
	}
	if m.resting = m.quiet(); m.resting {
		return m, nil
	}
	return m, demoTick(m.tickEpoch)
}

func (m model) updateDemo(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyCtrlC {
		return m, tea.Quit
	}
	switch m.demo {
	case demoVimTex:
		if m.vim == nil || m.vim.key(msg) {
			return m.leaveDemo()
		}
	case demoIncline:
		if msg.Type == tea.KeyEsc || msg.String() == "q" {
			return m.leaveDemo()
		}
		m.lift.key(msg.String())
	case demoBuds:
		if msg.Type == tea.KeyEsc || msg.String() == "q" {
			return m.leaveDemo()
		}
		m.buds.key(msg.String())
	}
	return m, nil
}

func (m model) viewDemo() string {
	switch {
	case m.demo == demoVimTex && m.vim != nil:
		return m.viewVimDemo()
	case m.demo == demoIncline && m.lift != nil:
		return m.viewLiftDemo()
	case m.demo == demoBuds && m.buds != nil:
		return m.viewBudsDemo()
	}
	return ""
}

// ── VimTex: modal editing + a concurrent collaborator ─────────────────────────

type vimDemo struct {
	buf      [][]rune
	row, col int
	insert   bool
	pending  string // "d" while waiting for dd, ":" while typing a command
	cmdline  string
	msg      string

	// The simulated collaborator: types her script one rune per tick at her
	// own caret, which shifts when you edit before it on the same line.
	ghostRow, ghostCol int
	script             []rune
	scriptPos          int
	ghostDone          bool
	ticks              int
}

const ghostName = "nova"

var vimStart = []string{
	`\section{Identities}`,
	`e^{i\pi} + 1 = 0`,
	`\sum_{n=1}^{\infty} 1/n^2 = \frac{\pi^2}{6}`,
	`\sqrt{a^2 + b^2} = c`,
	``,
}

func newVimDemo() *vimDemo {
	v := &vimDemo{row: 1, col: 0}
	for _, l := range vimStart {
		v.buf = append(v.buf, []rune(l))
	}
	// Nova types on the empty last line.
	v.ghostRow, v.ghostCol = len(v.buf)-1, 0
	v.script = []rune(`\int_0^1 x^2\,dx = \frac{1}{3}`)
	return v
}

func (v *vimDemo) tick() {
	v.ticks++
	if v.ghostDone || v.ticks%2 != 0 || v.ghostRow >= len(v.buf) {
		return
	}
	line := v.buf[v.ghostRow]
	col := min(v.ghostCol, len(line))
	r := v.script[v.scriptPos]
	v.buf[v.ghostRow] = append(line[:col], append([]rune{r}, line[col:]...)...)
	// Her insert shifts your caret if you're after her on the same line.
	if v.row == v.ghostRow && v.col >= col && (v.insert || v.col > col) {
		v.col++
	}
	v.ghostCol = col + 1
	v.scriptPos++
	if v.scriptPos >= len(v.script) {
		v.ghostDone = true
		v.msg = ghostName + " finished her line — both your edits are in the doc"
	}
}

// key handles one keystroke; it returns true when the demo should close.
func (v *vimDemo) key(msg tea.KeyMsg) bool {
	k := msg.String()
	if v.pending == ":" {
		switch msg.Type {
		case tea.KeyEnter:
			cmd := strings.TrimSpace(v.cmdline)
			v.pending, v.cmdline = "", ""
			switch cmd {
			case "q", "q!", "wq", "x":
				return true
			case "w":
				v.msg = "written — to a room that only lives in this demo"
			default:
				v.msg = "not an editor command: " + cmd
			}
		case tea.KeyEsc:
			v.pending, v.cmdline = "", ""
		case tea.KeyBackspace:
			if v.cmdline == "" {
				v.pending = ""
			} else {
				v.cmdline = v.cmdline[:len(v.cmdline)-1]
			}
		case tea.KeyRunes:
			v.cmdline += cleanText(string(msg.Runes), 16)
		}
		return false
	}
	if v.insert {
		switch msg.Type {
		case tea.KeyEsc:
			v.insert = false
			if v.col > 0 {
				v.col--
			}
		case tea.KeyBackspace:
			if v.col > 0 {
				line := v.buf[v.row]
				v.buf[v.row] = append(line[:v.col-1], line[v.col:]...)
				v.col--
				if v.row == v.ghostRow && v.ghostCol > v.col {
					v.ghostCol--
				}
			}
		case tea.KeyEnter:
			v.openLine(v.row+1, v.buf[v.row][v.col:])
			v.buf[v.row-1] = v.buf[v.row-1][:v.col]
			v.col = 0
		case tea.KeySpace:
			v.insertRunes([]rune{' '})
		case tea.KeyRunes:
			v.insertRunes([]rune(cleanText(string(msg.Runes), 8)))
		case tea.KeyLeft:
			v.col = max(0, v.col-1)
		case tea.KeyRight:
			v.col = min(len(v.buf[v.row]), v.col+1)
		}
		return false
	}
	// Normal mode.
	if v.pending == "d" {
		v.pending = ""
		if k == "d" {
			v.deleteLine()
		}
		return false
	}
	switch k {
	case "esc":
		return true
	case "h", "left":
		v.col = max(0, v.col-1)
	case "l", "right":
		v.col = min(max(0, len(v.buf[v.row])-1), v.col+1)
	case "j", "down":
		v.row = min(len(v.buf)-1, v.row+1)
	case "k", "up":
		v.row = max(0, v.row-1)
	case "0":
		v.col = 0
	case "$":
		v.col = max(0, len(v.buf[v.row])-1)
	case "i":
		v.insert = true
	case "a":
		v.insert = true
		v.col = min(len(v.buf[v.row]), v.col+1)
	case "A":
		v.insert = true
		v.col = len(v.buf[v.row])
	case "o":
		v.openLine(v.row+1, nil)
		v.col, v.insert = 0, true
	case "x":
		line := v.buf[v.row]
		if v.col < len(line) {
			v.buf[v.row] = append(line[:v.col], line[v.col+1:]...)
			if v.row == v.ghostRow && v.ghostCol > v.col {
				v.ghostCol--
			}
		}
	case "d":
		v.pending = "d"
	case ":":
		v.pending = ":"
	}
	if !v.insert {
		v.col = min(v.col, max(0, len(v.buf[v.row])-1))
	}
	return false
}

func (v *vimDemo) insertRunes(rs []rune) {
	line := v.buf[v.row]
	col := min(v.col, len(line))
	v.buf[v.row] = append(line[:col], append(append([]rune(nil), rs...), line[col:]...)...)
	if v.row == v.ghostRow && v.ghostCol >= col {
		v.ghostCol += len(rs) // her caret keeps its place in the text
	}
	v.col = col + len(rs)
}

// openLine inserts a line at index at, moving the collaborator down if needed.
func (v *vimDemo) openLine(at int, content []rune) {
	v.buf = append(v.buf[:at], append([][]rune{append([]rune(nil), content...)}, v.buf[at:]...)...)
	if v.ghostRow >= at {
		v.ghostRow++
	}
	v.row = at
}

func (v *vimDemo) deleteLine() {
	if len(v.buf) == 1 {
		v.buf[0] = nil
		return
	}
	at := v.row
	v.buf = append(v.buf[:at], v.buf[at+1:]...)
	switch {
	case v.ghostRow == at:
		// You deleted the line she was typing on; she starts it again below.
		v.buf = append(v.buf, nil)
		v.ghostRow, v.ghostCol, v.scriptPos, v.ghostDone = len(v.buf)-1, 0, 0, false
		v.msg = ghostName + ": hey, I was typing there! (starting again)"
	case v.ghostRow > at:
		v.ghostRow--
	}
	v.row = min(v.row, len(v.buf)-1)
}

var (
	reFrac  = regexp.MustCompile(`\\t?frac\{([^{}]*)\}\{([^{}]*)\}`)
	reSqrt  = regexp.MustCompile(`\\sqrt\{([^{}]*)\}`)
	reSect  = regexp.MustCompile(`\\section\{([^{}]*)\}`)
	reSupB  = regexp.MustCompile(`\^\{([^{}]*)\}`)
	reSubB  = regexp.MustCompile(`_\{([^{}]*)\}`)
	reSup   = regexp.MustCompile(`\^(\w)`)
	reSub   = regexp.MustCompile(`_(\w)`)
	reParen = regexp.MustCompile(`(^|[^\^_])\(([^()\s]{1,3})\)`)
	symbols = strings.NewReplacer(
		`\alpha`, "α", `\beta`, "β", `\gamma`, "γ", `\delta`, "δ", `\theta`, "θ",
		`\lambda`, "λ", `\mu`, "μ", `\pi`, "π", `\sigma`, "σ", `\phi`, "φ", `\omega`, "ω",
		`\infty`, "∞", `\sum`, "Σ", `\int`, "∫", `\cdot`, "·", `\times`, "×", `\leq`, "≤",
		`\geq`, "≥", `\neq`, "≠", `\to`, "→", `\,`, " ", `\;`, " ", `\quad`, "  ",
	)
	supMap = strings.NewReplacer("0", "⁰", "1", "¹", "2", "²", "3", "³", "4", "⁴", "5", "⁵",
		"6", "⁶", "7", "⁷", "8", "⁸", "9", "⁹", "+", "⁺", "-", "⁻", "n", "ⁿ", "i", "ⁱ")
	subMap = strings.NewReplacer("0", "₀", "1", "₁", "2", "₂", "3", "₃", "4", "₄", "5", "₅",
		"6", "₆", "7", "₇", "8", "₈", "9", "₉", "n", "ₙ", "i", "ᵢ", "=", "₌", "+", "₊")
)

// latexPreview renders a line of TeX into readable Unicode — a terminal-sized
// stand-in for VimTex's KaTeX preview.
func latexPreview(s string) string {
	s = reSect.ReplaceAllString(s, "§ $1")
	for i := 0; i < 3; i++ { // innermost first, for nested fractions
		s = reFrac.ReplaceAllString(s, "($1)/($2)")
		s = reSqrt.ReplaceAllString(s, "√($1)")
	}
	s = symbols.Replace(s)
	script := func(mark string, m *strings.Replacer) func(string) string {
		return func(x string) string {
			x = strings.Trim(x[1:], "{}")
			if out := m.Replace(x); !strings.ContainsAny(out, x) {
				return out
			} else if len([]rune(x)) == 1 {
				return mark + x
			}
			return mark + "(" + x + ")" // no Unicode form for all of it
		}
	}
	s = reSupB.ReplaceAllStringFunc(s, script("^", supMap))
	s = reSubB.ReplaceAllStringFunc(s, script("_", subMap))
	s = reSup.ReplaceAllStringFunc(s, script("^", supMap))
	s = reSub.ReplaceAllStringFunc(s, script("_", subMap))
	// Drop the parentheses around single tokens: (1)/(3) → 1/3.
	s = reParen.ReplaceAllString(s, "$1$2")
	return s
}

func (m model) viewVimDemo() string {
	v := m.vim
	t := m.theme()
	cursor := m.newStyle().Reverse(true)
	ghost := m.newStyle().Foreground(t.accent).Underline(true)

	paneW := clamp((m.width-5)/2, 20, 52)
	inner := paneW - 2 // inside the padding
	var src, prev []string
	for r, line := range v.buf {
		var b strings.Builder
		b.WriteString(m.styles.dim.Render(fmt.Sprintf("%2d ", r+1)))
		// Scroll long lines sideways (as Vim does with nowrap) so source and
		// preview rows stay aligned; the cursor line follows the caret.
		textW := inner - 3
		start := 0
		if r == v.row && v.col >= textW {
			start = v.col - textW + 1
		}
		for c := start; c <= len(line) && c < start+textW; c++ {
			ch := " "
			if c < len(line) {
				ch = string(line[c])
			} else if !(r == v.row && c == v.col) && !(r == v.ghostRow && c == v.ghostCol && !v.ghostDone) {
				break
			}
			switch {
			case r == v.row && c == v.col:
				b.WriteString(cursor.Render(ch))
			case r == v.ghostRow && c == v.ghostCol && !v.ghostDone:
				b.WriteString(ghost.Render(ch))
			default:
				b.WriteString(m.styles.body.Render(ch))
			}
		}
		src = append(src, b.String())
		p := latexPreview(string(line))
		if rs := []rune(p); len(rs) > inner {
			p = string(rs[:inner-1]) + "…"
		}
		prev = append(prev, m.styles.body.Render(p))
	}
	box := func(title string, lines []string) string {
		return m.newStyle().Border(lipgloss.RoundedBorder()).BorderForeground(t.rule).Padding(0, 1).Width(paneW).
			Render(m.styles.dim.Render(title) + "\n" + strings.Join(lines, "\n"))
	}
	panes := lipgloss.JoinHorizontal(lipgloss.Top, box("source", src), " ", box("preview", prev))

	mode := m.styles.name.Render("NORMAL")
	if v.insert {
		mode = m.styles.name.Render("-- INSERT --")
	}
	if v.pending == ":" {
		mode = m.styles.body.Render(":" + v.cmdline + "▌")
	}
	peer := ghost.Render(ghostName) + m.styles.dim.Render(" is typing")
	if v.ghostDone {
		peer = m.styles.dim.Render(ghostName + " is idle")
	}
	status := mode + m.styles.dim.Render("  ·  2 editors, ") + peer
	body := panes + "\n" + status + "\n"
	if v.msg != "" {
		body += m.styles.dim.Render(v.msg)
	}
	keys := []string{"hjkl", "move", "i a A o", "insert", "x dd", "delete", "esc", "leave"}
	if v.insert {
		keys = []string{"type", "to edit", "esc", "back to normal mode"}
	}
	return m.screen(m.header("VimTex", "a shared room, rendered live"), body, m.hints(keys...))
}

// ── Incline: double progression + an offline outbox ───────────────────────────

const (
	liftRepsLo, liftRepsHi = 5, 8
	liftSets               = 3
	liftStep               = 2.5 // kg: the smallest pair of plates
)

type liftSession struct {
	weight float64
	reps   []int
	rpe    []float64
	advice string
}

type liftDemo struct {
	weight  float64
	reps    int     // reps for the set being logged
	rpe     float64 // effort for the set being logged
	current liftSession
	history []liftSession
	misses  int // consecutive sessions below the rep range
	advice  string
	offline bool
	outbox  int // sets logged but not yet synced
	synced  int
	note    string
}

func newLiftDemo() *liftDemo {
	l := &liftDemo{weight: 80, reps: 8, rpe: 8}
	l.current = liftSession{weight: l.weight}
	return l
}

func (l *liftDemo) key(k string) {
	l.note = ""
	switch k {
	case "left", "h":
		l.reps = max(0, l.reps-1)
	case "right", "l":
		l.reps = min(15, l.reps+1)
	case "down", "j":
		l.rpe = math.Max(6, l.rpe-0.5)
	case "up", "k":
		l.rpe = math.Min(10, l.rpe+0.5)
	case "enter":
		if len(l.current.reps) >= liftSets {
			l.nextSession()
			return
		}
		l.current.reps = append(l.current.reps, l.reps)
		l.current.rpe = append(l.current.rpe, l.rpe)
		l.outbox++
		if !l.offline {
			l.synced += l.outbox // online: the outbox drains straight away
			l.outbox = 0
		}
		if len(l.current.reps) == liftSets {
			l.advice = l.coach()
			l.current.advice = l.advice
		}
	case "o":
		l.offline = !l.offline
		if l.offline {
			l.note = "offline — sets keep saving to SQLite on the device"
		} else {
			l.flush()
		}
	}
}

// flush pushes queued sets when online, like Incline's outbox replicating to
// Postgres.
func (l *liftDemo) flush() {
	if l.offline || l.outbox == 0 {
		return
	}
	l.note = fmt.Sprintf("back online — pushed %d queued set(s) from the outbox", l.outbox)
	l.synced += l.outbox
	l.outbox = 0
}

// coach applies double progression: work up the rep range at a weight, then
// add the smallest plates and start again at the bottom. Every suggestion
// carries its reason.
func (l *liftDemo) coach() string {
	s := l.current
	allTop, anyMiss := true, false
	var rpeSum float64
	for i, r := range s.reps {
		allTop = allTop && r >= liftRepsHi
		anyMiss = anyMiss || r < liftRepsLo
		rpeSum += s.rpe[i]
	}
	avgRPE := rpeSum / float64(len(s.rpe))
	switch {
	case anyMiss:
		l.misses++
		if l.misses >= 2 {
			l.weight = math.Floor(l.weight*0.9/liftStep) * liftStep
			l.misses = 0
			return fmt.Sprintf("Below %d reps two sessions running → deload to %.1f kg and build back up.", liftRepsLo, l.weight)
		}
		return fmt.Sprintf("A set fell below %d reps → hold %.1f kg. One rough day isn't a trend.", liftRepsLo, l.weight)
	case allTop && avgRPE <= 9:
		l.misses = 0
		l.weight += liftStep
		return fmt.Sprintf("%d+ reps on every set at RPE %.1f → add the smallest plates: %.1f kg, back to %d reps.", liftRepsHi, avgRPE, l.weight, liftRepsLo)
	case avgRPE >= 9.5:
		l.misses = 0
		return fmt.Sprintf("In range but grinding (RPE %.1f) → hold %.1f kg and recover before pushing.", avgRPE, l.weight)
	default:
		l.misses = 0
		return fmt.Sprintf("In the %d–%d range → keep %.1f kg and add a rep where you can.", liftRepsLo, liftRepsHi, l.weight)
	}
}

func (l *liftDemo) nextSession() {
	l.history = append(l.history, l.current)
	if len(l.history) > 4 {
		l.history = l.history[1:]
	}
	l.current = liftSession{weight: l.weight}
	l.advice = ""
	if l.weight > l.history[len(l.history)-1].weight {
		l.reps = liftRepsLo
	}
}

func joinInts(xs []int) string {
	parts := make([]string, len(xs))
	for i, x := range xs {
		parts[i] = fmt.Sprint(x)
	}
	return strings.Join(parts, " / ")
}

func (m model) viewLiftDemo() string {
	l := m.lift
	out := m.styles.name.Render("Back squat") + m.styles.dim.Render(fmt.Sprintf("   %d×%d–%d   @ %.1f kg", liftSets, liftRepsLo, liftRepsHi, l.current.weight)) + "\n\n"
	for i := 0; i < liftSets; i++ {
		switch {
		case i < len(l.current.reps):
			out += m.styles.body.Render(fmt.Sprintf("  set %d   %2d reps   RPE %.1f   ✓", i+1, l.current.reps[i], l.current.rpe[i])) + "\n"
		case i == len(l.current.reps):
			out += m.marker(true) + m.styles.name.Render(fmt.Sprintf("set %d   ‹ %2d reps ›   RPE %.1f ↕", i+1, l.reps, l.rpe)) + "\n"
		default:
			out += m.styles.dim.Render(fmt.Sprintf("  set %d   —", i+1)) + "\n"
		}
	}
	if l.advice != "" {
		out += "\n" + m.styles.name.Render("Next time") + "\n" + m.styles.body.Render(m.wrapText(l.advice, m.prose())) + "\n"
	}
	if len(l.history) > 0 {
		out += "\n" + m.styles.dim.Render("history") + "\n"
		for _, h := range l.history {
			out += m.styles.dim.Render(fmt.Sprintf("  %.1f kg   %s", h.weight, joinInts(h.reps))) + "\n"
		}
	}
	net := m.styles.name.Render("● online")
	if l.offline {
		net = m.styles.dim.Render("○ offline")
	}
	out += "\n" + net + m.styles.dim.Render(fmt.Sprintf("   outbox: %d pending · %d synced", l.outbox, l.synced)) + "\n"
	if l.note != "" {
		out += m.styles.dim.Render(l.note) + "\n"
	}
	keys := []string{"← →", "reps", "↑ ↓", "RPE", "enter", "log set"}
	if len(l.current.reps) >= liftSets {
		keys = []string{"enter", "next session"}
	}
	network := "go offline"
	if l.offline {
		network = "go online"
	}
	return m.screen(m.header("Incline", "the offline coach"), out,
		m.hints(append(keys, "o", network, "esc", "back")...))
}

// ── Buds: converge on a destination, steps never written to the database ──────────────────────────

const budsW, budsH = 44, 13

type bud struct {
	name rune
	x, y int
	here bool
}

type budsDemo struct {
	you     bud
	friends []bud
	destX   int
	destY   int
	relayed int // location updates fanned out client to client
	ticks   int
}

func newBudsDemo() *budsDemo {
	return &budsDemo{
		you:     bud{name: '@', x: 3, y: 10},
		friends: []bud{{name: 'a', x: 2, y: 1}, {name: 'r', x: 41, y: 11}},
		destX:   34, destY: 3,
	}
}

func (b *budsDemo) key(k string) {
	moved := true
	switch k {
	case "left", "h":
		b.you.x = max(0, b.you.x-1)
	case "right", "l":
		b.you.x = min(budsW-1, b.you.x+1)
	case "up", "k":
		b.you.y = max(0, b.you.y-1)
	case "down", "j":
		b.you.y = min(budsH-1, b.you.y+1)
	case "r":
		*b = *newBudsDemo()
		moved = false
	default:
		moved = false
	}
	if moved && !b.you.here {
		b.relayed += len(b.friends) // your position goes to each bud; the step itself is not saved
		b.you.here = b.arrived(b.you)
	}
}

func (b *budsDemo) arrived(p bud) bool {
	return abs(p.x-b.destX) <= 1 && abs(p.y-b.destY) <= 1
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func (b *budsDemo) tick() {
	b.ticks++
	if b.ticks%3 != 0 {
		return
	}
	for i := range b.friends {
		f := &b.friends[i]
		if f.here {
			continue
		}
		// Walk the longer axis first, roughly like following streets.
		dx, dy := b.destX-f.x, b.destY-f.y
		if abs(dx) >= abs(dy) {
			f.x += sign(dx)
		} else {
			f.y += sign(dy)
		}
		b.relayed += len(b.friends) // to you and the other bud
		f.here = b.arrived(*f)
	}
}

func sign(x int) int {
	switch {
	case x > 0:
		return 1
	case x < 0:
		return -1
	}
	return 0
}

func (b *budsDemo) everyoneHere() bool {
	if !b.you.here {
		return false
	}
	for _, f := range b.friends {
		if !f.here {
			return false
		}
	}
	return true
}

func (m model) viewBudsDemo() string {
	b := m.buds
	t := m.theme()
	grid := make([][]string, budsH)
	for y := range grid {
		grid[y] = make([]string, budsW)
		for x := range grid[y] {
			switch {
			case y == 6 || x == 18:
				grid[y][x] = m.styles.dim.Render("·") // two "streets" for texture
			default:
				grid[y][x] = " "
			}
		}
	}
	grid[b.destY][b.destX] = m.styles.name.Render("★")
	for _, f := range b.friends {
		grid[f.y][f.x] = m.styles.body.Render(string(f.name))
	}
	grid[b.you.y][b.you.x] = m.newStyle().Foreground(t.accent).Bold(true).Render("@")

	var rows []string
	for _, r := range grid {
		rows = append(rows, strings.Join(r, ""))
	}
	mapBox := m.newStyle().Border(lipgloss.RoundedBorder()).BorderForeground(t.rule).Render(strings.Join(rows, "\n"))

	status := func(name string, p bud) string {
		if p.here {
			return m.styles.name.Render("✓ ") + m.styles.body.Render(name+" arrived")
		}
		d := abs(p.x-b.destX) + abs(p.y-b.destY)
		return m.styles.dim.Render(fmt.Sprintf("· %s  %d blocks away", name, d))
	}
	total := 1 + len(b.friends)
	relayed := m.styles.dim.Render(pad("updates relayed", 24)) + m.styles.body.Render(fmt.Sprint(b.relayed))
	saved := m.styles.dim.Render(pad("steps in Postgres", 24)) + m.styles.body.Render("0")
	spots := m.styles.dim.Render(pad("last spots in Postgres", 24)) + m.styles.body.Render(fmt.Sprint(total))
	people := []string{status("you (@)", b.you), status("asha (a)", b.friends[0]), status("rohan (r)", b.friends[1])}

	head := m.header("Buds", "meet at the ★")
	foot := m.hints("← ↑ → ↓", "walk", "r", "restart", "esc", "back")
	const sideW = 30
	if m.width > 0 && m.width < lipgloss.Width(mapBox)+3+sideW {
		// Narrow: the essentials go under the map.
		last := m.styles.dim.Render(m.wrapText(fmt.Sprintf("%d updates relayed. In Postgres: 0 steps, %d last spots", b.relayed, total), m.width))
		if b.everyoneHere() {
			last = m.styles.name.Render("Everyone's here.")
		}
		who := func(name string, p bud) string {
			if p.here {
				return m.styles.name.Render(name + " ✓")
			}
			return m.styles.dim.Render(fmt.Sprintf("%s %d away", name, abs(p.x-b.destX)+abs(p.y-b.destY)))
		}
		row := who("you", b.you) + "   " + who("asha", b.friends[0]) + "   " + who("rohan", b.friends[1])
		return m.screen(head, mapBox+"\n"+row+"\n"+last, foot)
	}
	side := []string{m.styles.dim.Render("room ") + m.styles.name.Render("K7Q2XP") + m.styles.dim.Render(fmt.Sprintf(", %d buds", total)), ""}
	side = append(side, people...)
	side = append(side, "", relayed, saved, spots, "")
	if b.everyoneHere() {
		side = append(side, m.styles.name.Render("Everyone's here."))
	} else {
		side = append(side, m.styles.dim.Render(m.wrapText("Postgres keeps one last-seen spot per person, for late joiners. The steps between are only relayed.", sideW)))
	}
	body := lipgloss.JoinHorizontal(lipgloss.Top, mapBox, "   ", strings.Join(side, "\n"))
	return m.screen(head, body, foot)
}
