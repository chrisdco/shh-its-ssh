package main

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// ── Night sky ─────────────────────────────────────────────────────────────────
// The top of the home page: the name in letters, a few stars that fade in and
// out where they are, and a crescent moon when there is room for one and the
// portrait is not shown.

const asciiName = `
      __       _
 ____/ /  ____(_)__
/ __/ _ \/ __/ (_-<
\__/_//_/_/ /_/___/
`

// The moon is drawn in the same strokes as the name, so it needs no color or
// special glyphs.
const asciiMoon = `
    _.._
  .' .-'` + "`" + `
 /  /
 |  |
 \  '.___.;
  '._  _.'
`

const (
	skyRows  = 6  // one row above the name, four of name, one below
	moonFrom = 90 // narrowest page that gets the moon
	moonCol  = 76
)

// star is a fixed point that brightens once per period (in 100ms frames).
type star struct{ x, y, period, offset int }

// Placed by hand so the sky stays balanced at every width: narrower pages
// simply show the ones that fit.
var stars = []star{
	{2, 0, 83, 0}, {12, 0, 97, 40}, {24, 1, 71, 12}, {22, 5, 89, 61},
	{31, 4, 103, 25}, {37, 0, 79, 50}, {45, 3, 91, 5}, {52, 1, 101, 70},
	{50, 5, 73, 33}, {63, 4, 87, 18}, {66, 0, 107, 55}, {72, 3, 93, 80},
	{91, 1, 81, 44}, {93, 5, 99, 9},
}

// twinkle returns a star's glyph at a frame, and whether it is lit. Stars rest
// as a dim point and take about two seconds to brighten and fade.
func (s star) twinkle(frame int) (string, bool) {
	switch p := (frame + s.offset) % s.period; {
	case p < 4, p >= 20 && p < 24:
		return "⋆", false
	case p < 8, p >= 16 && p < 20:
		return "✧", true
	case p < 16:
		return "✦", true
	default:
		return "·", false
	}
}

// renderSky draws the sky across the canvas, with the moon only if asked for.
func (m model) renderSky(moon bool) string {
	type cell struct {
		s     string
		style lipgloss.Style
	}
	grid := make([]map[int]cell, skyRows)
	for y := range grid {
		grid[y] = map[int]cell{}
	}
	w := m.width
	if w <= 0 {
		w = proseWidth
	}
	for _, s := range stars {
		if s.x >= w {
			continue
		}
		g, lit := s.twinkle(m.frame)
		st := m.styles.rule
		if lit {
			st = m.styles.body
		}
		grid[s.y][s.x] = cell{g, st}
	}
	put := func(art []string, x0, y0 int, st lipgloss.Style) {
		for y, line := range art {
			x := x0
			for _, r := range line {
				if r != ' ' {
					grid[y0+y][x] = cell{string(r), st}
				}
				x++
			}
		}
	}
	put(strings.Split(strings.Trim(asciiName, "\n"), "\n"), 0, 1, m.styles.name)
	if moon && m.width >= moonFrom {
		put(strings.Split(strings.Trim(asciiMoon, "\n"), "\n"), moonCol, 0, m.styles.body)
	}

	rows := make([]string, skyRows)
	for y := range grid {
		var b strings.Builder
		blank := 0
		for x := 0; x < w; x++ {
			c, ok := grid[y][x]
			if !ok {
				blank++
				continue
			}
			b.WriteString(strings.Repeat(" ", blank))
			blank = 0
			// Letters and moon rows are runs of one style: draw them together.
			run := c.s
			for nx, more := grid[y][x+1]; more && nx.style.GetForeground() == c.style.GetForeground(); nx, more = grid[y][x+1] {
				run += nx.s
				x++
			}
			b.WriteString(c.style.Render(run))
		}
		rows[y] = b.String()
	}
	return strings.Join(rows, "\n")
}
