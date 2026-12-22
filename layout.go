package main

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// ── Page layout ───────────────────────────────────────────────────────────────
// Every page is laid out on the same canvas: a left margin, a capped width that
// is centred in wide windows, a title with a rule, the body, and one line of
// key hints. View() applies the margin and the cap, so views draw from column 0
// and treat m.width as the space they really have.

const (
	pageMargin  = 2
	canvasWidth = 100 // widest a page gets, margins included
	proseWidth  = 66  // longest comfortable line of running text
)

// canvas returns a copy of the model whose width is the drawable page width.
func (m model) canvas() model {
	if m.width > 0 {
		m.width = min(m.width, canvasWidth) - 2*pageMargin
	}
	return m
}

// place indents a drawn page onto the visitor's terminal.
func (m model) place(page string) string {
	left := pageMargin
	if m.width > canvasWidth {
		left += (m.width - canvasWidth) / 2
	}
	pad := strings.Repeat(" ", left)
	lines := strings.Split(page, "\n")
	for i, l := range lines {
		if l != "" {
			lines[i] = pad + l
		}
	}
	return strings.Join(lines, "\n")
}

// prose is the wrap width for running text on this canvas.
func (m model) prose() int { return clamp(m.width, 30, proseWidth) }

// header draws a page title, an optional subtitle, and the rule under them.
func (m model) header(title, sub string) string {
	out := m.styles.name.Render(title)
	if sub != "" {
		out += m.styles.dim.Render("  " + sub)
	}
	return "\n" + out + "\n" + m.styles.rule.Render(strings.Repeat("─", m.prose())) + "\n\n"
}

// screen stacks a header, body and footer. When the window is too short the
// body gives way, so the title and the key hints always stay visible.
func (m model) screen(head, body, foot string) string {
	body = strings.TrimRight(body, "\n")
	if m.height > 0 {
		room := max(1, m.height-strings.Count(head, "\n")-lipgloss.Height(foot)-1)
		if lines := strings.Split(body, "\n"); len(lines) > room {
			body = strings.Join(lines[:room], "\n")
		}
	}
	return head + body + "\n\n" + foot
}

// hints renders key/label pairs as the footer line, wrapping between pairs.
func (m model) hints(pairs ...string) string {
	var b strings.Builder
	col := 0
	for i := 0; i+1 < len(pairs); i += 2 {
		w := lipgloss.Width(pairs[i] + " " + pairs[i+1])
		if col > 0 {
			if m.width > 0 && col+3+w > m.width {
				b.WriteString("\n")
				col = 0
			} else {
				b.WriteString(m.styles.rule.Render(" · "))
				col += 3
			}
		}
		b.WriteString(m.styles.body.Render(pairs[i]) + m.styles.dim.Render(" "+pairs[i+1]))
		col += w
	}
	return b.String()
}

// marker is the two-cell slot in front of a list row or tab.
func (m model) marker(selected bool) string {
	if selected {
		return m.styles.name.Render("✦ ")
	}
	return "  "
}

// item renders a selectable label.
func (m model) item(label string, selected bool) string {
	if selected {
		return m.styles.name.Render(label)
	}
	return m.styles.body.Render(label)
}

// window picks which of n rows to show so the cursor stays in view.
func window(n, cursor, rows int) (from, to int) {
	if rows >= n {
		return 0, n
	}
	rows = max(1, rows)
	from = clamp(cursor-rows/2, 0, n-rows)
	return from, from + rows
}

// pad right-pads to a display width.
func pad(s string, w int) string {
	return s + strings.Repeat(" ", max(0, w-lipgloss.Width(s)))
}

// truncate shortens s to a display width, marking the cut.
func truncate(s string, w int) string {
	if lipgloss.Width(s) <= w {
		return s
	}
	rs := []rune(s)
	for len(rs) > 0 && lipgloss.Width(string(rs))+1 > w {
		rs = rs[:len(rs)-1]
	}
	return string(rs) + "…"
}

// fitList drops whole items from the end of a " · " list until it fits w.
func fitList(s string, w int) string {
	for lipgloss.Width(s) > w {
		i := strings.LastIndex(s, " · ")
		if i < 0 {
			return truncate(s, w)
		}
		s = s[:i]
	}
	return s
}

// theme is the active palette, adjusted to what the terminal can show.
func (m model) theme() theme { return themes[m.themeIndex].on(m.colorProfile()) }

// ── Text ──────────────────────────────────────────────────────────────────────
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

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
