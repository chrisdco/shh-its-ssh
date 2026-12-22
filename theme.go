package main

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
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

func (m model) colorProfile() termenv.Profile {
	if m.renderer == nil {
		return termenv.Ascii
	}
	return m.renderer.ColorProfile()
}

// ── Color support ─────────────────────────────────────────────────────────────

// profileFor maps the visitor's $TERM to a color profile. SSH doesn't forward
// $COLORTERM, so terminals known for truecolor are matched by name.
func profileFor(term string) termenv.Profile {
	has := func(names ...string) bool {
		for _, n := range names {
			if strings.Contains(term, n) {
				return true
			}
		}
		return false
	}
	switch {
	case has("truecolor", "24bit", "-direct", "kitty", "ghostty", "alacritty", "wezterm", "foot"):
		return termenv.TrueColor
	case has("256color"):
		return termenv.ANSI256
	case has("color", "ansi", "xterm", "screen", "tmux", "rxvt", "linux"):
		return termenv.ANSI
	default:
		return termenv.Ascii
	}
}

// on picks named colors on 16-color terminals. Left to nearest-match, the muted
// text turns bright blue there.
func (t theme) on(p termenv.Profile) theme {
	if p == termenv.ANSI {
		t.accent, t.fg, t.dim, t.rule = t.ansi, "7", "8", "8"
	}
	return t
}
