package main

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ── Console ───────────────────────────────────────────────────────────────────
// A Claude Code–style way through the same content: a welcome panel, a
// transcript of commands and answers, a bordered prompt with slash-command
// completion, and a status line. Opened with "/" (or ":") on the home page, or
// via the Console menu item. It never animates, so it costs nothing to idle in.

type consoleEntry struct {
	cmd, out string
}

type consoleState struct {
	input   string
	log     []consoleEntry
	sel     int      // highlighted suggestion
	past    []string // submitted commands, for ↑/↓ recall
	pastPos int
}

type consoleCmd struct {
	name, args, desc string
	run              func(m model, arg string) (model, string, tea.Cmd)
}

// consoleCmds is the command palette, in the order /help lists it. It's filled
// in init because /help reads consoleCmds itself, which a package-level
// initializer would reject as an initialization cycle.
var consoleCmds []consoleCmd

func init() {
	consoleCmds = []consoleCmd{
		{"/help", "", "list commands", func(m model, _ string) (model, string, tea.Cmd) {
			return m, consoleHelp(), nil
		}},
		{"/about", "", "who chris is", func(m model, _ string) (model, string, tea.Cmd) {
			return m, fullName + "\n\nChris " + bioLead + "\n\n" + bioWork + "\n\n" + bioEdu + " " + bioFocus, nil
		}},
		{"/projects", "", "selected work", func(m model, _ string) (model, string, tea.Cmd) {
			var b strings.Builder
			for _, c := range creations {
				fmt.Fprintf(&b, "%-22s %s\n", c.name, c.tech)
			}
			b.WriteString("\n/project <name> for details")
			return m, b.String(), nil
		}},
		{"/project", "<name>", "details on one project", func(m model, arg string) (model, string, tea.Cmd) {
			c, ok := findCreation(arg)
			if !ok {
				return m, "No project called " + quoteOr(arg, "that") + ". Try /projects.", nil
			}
			return m, c.name + "  ·  " + c.tech + "\n\n" + c.summary + "\n\n" + c.url, nil
		}},
		{"/demo", "<name>", "play a project demo (" + demoNames() + ")", func(m model, arg string) (model, string, tea.Cmd) {
			k := demoByName(arg)
			if k == demoNone {
				return m, "Demos: " + demoNames() + ". Try /demo " + strings.ToLower(strings.Split(demoNames(), ", ")[0]) + ".", nil
			}
			m, cmd := m.startDemo(k)
			return m, "", cmd
		}},
		{"/card", "", "contact card with a QR code", func(m model, _ string) (model, string, tea.Cmd) {
			return m, strings.TrimRight(cardWithQR(), "\n"), nil
		}},
		{"/now", "", "recently pushed on GitHub", func(m model, _ string) (model, string, tea.Cmd) {
			return m, strings.TrimRight(nowText(), "\n"), nil
		}},
		{"/contact", "", "where to find chris", func(m model, _ string) (model, string, tea.Cmd) {
			return m, strings.TrimRight(linksText(), "\n"), nil
		}},
		{"/resume", "", "plaintext resume", func(m model, _ string) (model, string, tea.Cmd) {
			return m, strings.TrimRight(resumeText(), "\n"), nil
		}},
		{"/download", "", "grab the vCard, resume or card", func(m model, _ string) (model, string, tea.Cmd) {
			return m, "From your own shell:\n\nscp <host>:chris.vcf .\nscp <host>:resume.txt .\nscp <host>:card.txt .", nil
		}},
		{"/guestbook", "", "open the live guestbook", func(m model, _ string) (model, string, tea.Cmd) {
			m, cmd := m.goGuestbook()
			return m, "", cmd
		}},
		{"/theme", "[name]", "switch colors (" + themeNames() + ")", func(m model, arg string) (model, string, tea.Cmd) {
			m = m.setTheme(arg)
			return m, "Theme: " + themes[m.themeIndex].name, nil
		}},
		{"/portrait", "[style]", "sketch, photo, dither, ascii or off", func(m model, arg string) (model, string, tea.Cmd) {
			switch strings.ToLower(arg) {
			case "off":
				m.portrait = portraitOff
			case "sketch":
				m.portrait = portraitSketch
			case "photo":
				m.portrait = portraitPhoto
			case "dither":
				m.portrait = portraitDither
			case "ascii":
				m.portrait = portraitASCII
			default:
				m.portrait = (m.portrait + 1) % numPortraitStyles
			}
			return m, "Portrait: " + m.portrait.String() + " (see it with /home)", nil
		}},
		{"/clear", "", "clear the transcript", func(m model, _ string) (model, string, tea.Cmd) {
			m.console.log = nil
			return m, "", nil
		}},
		{"/home", "", "back to the landing page", func(m model, _ string) (model, string, tea.Cmd) {
			m, cmd := m.goHome()
			return m, "", cmd
		}},
		{"/exit", "", "disconnect", func(m model, _ string) (model, string, tea.Cmd) {
			return m, "", tea.Quit
		}},
	}
}

func consoleHelp() string {
	var b strings.Builder
	for _, c := range consoleCmds {
		fmt.Fprintf(&b, "%-20s %s\n", strings.TrimSpace(c.name+" "+c.args), c.desc)
	}
	return strings.TrimRight(b.String(), "\n")
}

func themeNames() string {
	names := make([]string, len(themes))
	for i, t := range themes {
		names[i] = t.name
	}
	return strings.Join(names, ", ")
}

func quoteOr(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return `"` + s + `"`
}

func findCreation(name string) (creation, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return creation{}, false
	}
	for _, c := range creations {
		if strings.ToLower(c.name) == name {
			return c, true
		}
	}
	for _, c := range creations {
		if strings.HasPrefix(strings.ToLower(c.name), name) {
			return c, true
		}
	}
	return creation{}, false
}

// setTheme switches to a named theme, or the next one when name is empty or
// unknown.
func (m model) setTheme(name string) model {
	idx := (m.themeIndex + 1) % len(themes)
	for i, t := range themes {
		if strings.EqualFold(t.name, strings.TrimSpace(name)) {
			idx = i
		}
	}
	m.themeIndex = idx
	if m.renderer != nil {
		m.styles = makeStyles(m.renderer, themes[idx])
	}
	return m
}

func (m model) openConsole() (model, tea.Cmd) {
	m.page = pageConsole
	m.console.input = ""
	m.console.sel = 0
	return m, nil
}

// suggestions are the commands matching what's typed so far.
func (c consoleState) suggestions() []consoleCmd {
	in := strings.ToLower(c.input)
	if !strings.HasPrefix(in, "/") || strings.Contains(in, " ") {
		return nil
	}
	var out []consoleCmd
	for _, cmd := range consoleCmds {
		if strings.HasPrefix(cmd.name, in) {
			out = append(out, cmd)
		}
	}
	// An exact match goes first, so Enter on "/project" runs /project rather
	// than the longer /projects.
	for i, cmd := range out {
		if cmd.name == in {
			out[0], out[i] = out[i], out[0]
		}
	}
	if len(out) == 1 && out[0].name == in {
		return nil // fully typed: nothing left to suggest
	}
	return out
}

func (m model) updateConsole(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	c := &m.console
	sugg := c.suggestions()
	switch msg.Type {
	case tea.KeyCtrlC:
		return m, tea.Quit
	case tea.KeyEsc:
		if c.input != "" {
			c.input, c.sel = "", 0
			return m, nil
		}
		return m.goHome()
	case tea.KeyCtrlL:
		c.log = nil
	case tea.KeyUp:
		if len(sugg) > 0 {
			c.sel = (c.sel - 1 + len(sugg)) % len(sugg)
		} else if c.pastPos > 0 {
			c.pastPos--
			c.input = c.past[c.pastPos]
		}
	case tea.KeyDown:
		if len(sugg) > 0 {
			c.sel = (c.sel + 1) % len(sugg)
		} else if c.pastPos < len(c.past)-1 {
			c.pastPos++
			c.input = c.past[c.pastPos]
		} else {
			c.pastPos, c.input = len(c.past), ""
		}
	case tea.KeyTab:
		if len(sugg) > 0 {
			c.input = sugg[c.sel%len(sugg)].name + " "
			c.sel = 0
		}
	case tea.KeyEnter:
		if len(sugg) > 0 {
			// Enter on a partial command runs the highlighted suggestion.
			c.input = sugg[c.sel%len(sugg)].name
		}
		return m.submitConsole()
	case tea.KeyBackspace, tea.KeyDelete:
		if r := []rune(c.input); len(r) > 0 {
			c.input = string(r[:len(r)-1])
		}
		c.sel = 0
	case tea.KeySpace:
		if len([]rune(c.input)) < 120 {
			c.input += " "
		}
	case tea.KeyRunes:
		if len([]rune(c.input)) < 120 {
			c.input += cleanText(string(msg.Runes), 120)
		}
		c.sel = 0
	}
	return m, nil
}

func (m model) submitConsole() (tea.Model, tea.Cmd) {
	line := strings.TrimSpace(m.console.input)
	m.console.input, m.console.sel = "", 0
	if line == "" {
		return m, nil
	}
	m.console.past = append(m.console.past, line)
	if len(m.console.past) > 50 {
		m.console.past = m.console.past[1:]
	}
	m.console.pastPos = len(m.console.past)

	name, arg, _ := strings.Cut(line, " ")
	name = strings.ToLower(name)
	arg = strings.TrimSpace(arg)

	var out string
	var cmd tea.Cmd
	found := false
	for _, c := range consoleCmds {
		if c.name == name {
			m, out, cmd = c.run(m, arg)
			found = true
			break
		}
	}
	if !found {
		switch p, ok := findCreation(strings.TrimPrefix(line, "/")); {
		case ok:
			out = p.name + "  ·  " + p.tech + "\n\n" + p.summary + "\n\n" + p.url
		case strings.HasPrefix(line, "/"):
			out = "Unknown command " + name + ". Try /help."
		default:
			out = "This is a shell, not a chatbot — no AI behind the curtain. Try /help, or /guestbook to leave chris a note."
		}
	}
	if name == "/clear" || m.page != pageConsole {
		return m, cmd
	}
	m.console.log = append(m.console.log, consoleEntry{cmd: line, out: out})
	if len(m.console.log) > 40 {
		m.console.log = m.console.log[len(m.console.log)-40:]
	}
	return m, cmd
}

// ── Console view ──────────────────────────────────────────────────────────────

func (m model) newStyle() lipgloss.Style {
	if m.renderer != nil {
		return m.renderer.NewStyle()
	}
	return lipgloss.NewStyle()
}

func (m model) viewConsole() string {
	t := m.theme()
	w := clamp(m.width, 40, 96)
	inner := w - 4
	panel := m.newStyle().Border(lipgloss.RoundedBorder()).BorderForeground(t.rule).Padding(0, 1).Width(w - 2)
	prompt := m.newStyle().Border(lipgloss.RoundedBorder()).BorderForeground(t.accent).Padding(0, 1).Width(w - 2)

	welcome := panel.Render(
		m.styles.name.Render("✻ ") + m.styles.body.Render("Welcome to ") + m.styles.name.Render("chris") + m.styles.body.Render("'s terminal") + "\n\n" +
			m.styles.dim.Render("  /help lists commands, tab completes, ↑ ↓ recalls"))

	// Transcript: newest at the bottom, clipped to the space available.
	var lines []string
	for _, e := range m.console.log {
		lines = append(lines, m.styles.dim.Render("> "+e.cmd))
		if e.out != "" {
			for i, l := range strings.Split(m.wrapBlock(e.out, inner-4), "\n") {
				lead := "  "
				if i == 0 {
					lead = m.styles.name.Render("● ")
				}
				lines = append(lines, lead+m.styles.body.Render(l))
			}
		}
		lines = append(lines, "")
	}

	input := m.console.input
	var box string
	if input == "" {
		box = prompt.Render(m.styles.name.Render("> ") + m.styles.name.Render("▌") + m.styles.dim.Render(" try /projects"))
	} else {
		box = prompt.Render(m.styles.name.Render("> ") + m.styles.body.Render(input) + m.styles.name.Render("▌"))
	}

	var sugg []string
	for i, c := range m.console.suggestions() {
		label := fmt.Sprintf("  %-12s", c.name)
		if i == m.console.sel {
			sugg = append(sugg, m.styles.name.Render(label)+m.styles.body.Render(c.desc))
		} else {
			sugg = append(sugg, m.styles.dim.Render(label+c.desc))
		}
	}

	online := ""
	if m.presence.count > 1 {
		online = fmt.Sprintf(" · %d online", m.presence.count)
	}
	status := m.styles.dim.Render("  chris@ssh · "+t.name+online) + m.styles.rule.Render(" · ") + m.hints("ctrl+l", "clear", "esc", "home")

	// Fit the transcript between the fixed parts.
	fixed := lipgloss.Height(box) + len(sugg) + 2
	parts := []string{welcome, ""}
	if m.height > 0 && len(lines) > m.height-fixed-lipgloss.Height(welcome)-1 {
		parts = []string{""} // the answer matters more than the welcome by now
	} else {
		fixed += lipgloss.Height(welcome)
	}
	if room := m.height - fixed; m.height > 0 && len(lines) > room {
		if room < 0 {
			room = 0
		}
		lines = lines[len(lines)-room:]
	}

	parts = append(parts, lines...)
	parts = append(parts, box)
	parts = append(parts, sugg...)
	parts = append(parts, status)
	return strings.Join(parts, "\n")
}

// wrapBlock wraps each line of a multi-line block, preserving blank lines and
// lines that are already short (tables, lists).
func (m model) wrapBlock(s string, width int) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if lipgloss.Width(l) <= width {
			out = append(out, l)
			continue
		}
		// Keep the columns of "/command   description" rows.
		if i := strings.LastIndex(l, "  "); i > 0 && lipgloss.Width(l[:i+2]) < width/2 {
			label := l[:i+2]
			indent := strings.Repeat(" ", lipgloss.Width(label))
			for n, d := range strings.Split(m.wrapText(l[i+2:], width-len(indent)), "\n") {
				if n > 0 {
					label = indent
				}
				out = append(out, label+d)
			}
			continue
		}
		out = append(out, m.wrapText(l, width))
	}
	return strings.Join(out, "\n")
}
