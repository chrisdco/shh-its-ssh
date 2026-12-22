package main

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/charmbracelet/bubbles/viewport"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/glamour/ansi"
	glamourstyles "github.com/charmbracelet/glamour/styles"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// ── Article reader ────────────────────────────────────────────────────────────
// Reflections are Markdown, rendered by glamour into a scrolling viewport.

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
