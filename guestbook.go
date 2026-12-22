package main

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ── Guestbook page ────────────────────────────────────────────────────────────

// postCooldown is the minimum gap between guestbook posts from one session.
const postCooldown = 4 * time.Second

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
