package main

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// ── Home page ─────────────────────────────────────────────────────────────────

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

// bootFrames is how long (in 100ms ticks) the intro sequence plays before it
// auto-advances to the landing page.
const bootFrames = 26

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
