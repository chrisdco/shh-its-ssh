package main

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// pages builds one model per screen a visitor can reach.
func pages(t *testing.T, w, h int) map[string]model {
	t.Helper()
	base := testModel()
	base.width, base.height = w, h
	at := func(p page) model { m := base; m.page = p; return m }
	out := map[string]model{
		"boot": at(pageBoot), "home": at(pageHome), "creations": at(pageCreations),
		"reflections": at(pageReflections), "contacts": at(pageContacts), "secret": at(pageSecret),
		"guestbook": at(pageGuestbook), "console": at(pageConsole),
		"article": base.openArticle(articles[0]),
	}
	last := at(pageCreations)
	last.createIndex = len(creations) - 1
	out["creations, last"] = last
	full := at(pageGuestbook)
	full.input = strings.Repeat("wide draft ", 11)
	for i := 0; i < maxGuestEntries; i++ {
		full.presence.entries = append(full.presence.entries, guestEntry{"a-very-long-visitor-name", strings.Repeat("words ", 20)})
	}
	out["guestbook, full"] = full
	for _, k := range []demoKind{demoVimTex, demoIncline, demoBuds} {
		m, _ := base.startDemo(k)
		out[fmt.Sprintf("demo %d", k)] = m
	}
	snake, _ := base.startSnake()
	out["snake"] = snake
	return out
}

func TestEveryPageFitsTheWindow(t *testing.T) {
	for _, size := range [][2]int{{50, 24}, {60, 24}, {80, 24}, {84, 30}, {100, 32}, {140, 40}, {220, 60}} {
		w, h := size[0], size[1]
		for name, m := range pages(t, w, h) {
			v := m.View()
			if got := lipgloss.Width(v); got > w {
				t.Errorf("%s at %dx%d is %d wide:\n%s", name, w, h, got, v)
			}
			if got := lipgloss.Height(v); got > h {
				t.Errorf("%s at %dx%d is %d tall", name, w, h, got)
			}
			if name != "boot" && !strings.Contains(v, "esc") && !strings.Contains(v, "quit") {
				t.Errorf("%s at %dx%d lost its key hints:\n%s", name, w, h, v)
			}
		}
	}
}

func TestHomeOpensOnCreations(t *testing.T) {
	m := testModel()
	m.page = pageHome
	if !strings.Contains(m.View(), "✦ Creations") || press(m, tea.KeyEnter).page != pageCreations {
		t.Fatal("home should open with Creations selected")
	}
}

func TestShortHomeKeepsNameAndTabs(t *testing.T) {
	m := testModel()
	m.page = pageHome
	m.width, m.height = 60, 14
	v := m.View()
	for _, want := range []string{"____/ /", "software engineer", "Creations", "Console", "quit"} {
		if !strings.Contains(v, want) {
			t.Fatalf("short home lost %q:\n%s", want, v)
		}
	}
}

func TestCreationsScrollsWithTheCursor(t *testing.T) {
	m := testModel()
	m.page = pageCreations
	m.width, m.height = 80, 20
	for i, c := range creations {
		if v := m.View(); !strings.Contains(v, "✦ "+c.name) || !strings.Contains(v, "Creations") {
			t.Fatalf("project %d (%s) should be on screen:\n%s", i, c.name, v)
		}
		m = press(m, tea.KeyDown)
	}
}

func TestGuestbookStates(t *testing.T) {
	m := testModel()
	m.page = pageGuestbook
	m.presence = hubState{count: 1, visits: 1}
	v := m.View()
	for _, want := range []string{"The wall is empty", "leave a mark", "1 visit all-time"} {
		if !strings.Contains(v, want) {
			t.Fatalf("empty guestbook missing %q:\n%s", want, v)
		}
	}
	m.input = "hello"
	if v := m.View(); !strings.Contains(v, "signing as nova") || !strings.Contains(v, "nova, 5/120") {
		t.Fatalf("a draft should show who signs it and its length:\n%s", v)
	}
}

func TestProfileFor(t *testing.T) {
	for term, want := range map[string]termenv.Profile{
		"xterm-kitty": termenv.TrueColor, "xterm-ghostty": termenv.TrueColor, "alacritty": termenv.TrueColor,
		"xterm-256color": termenv.ANSI256, "tmux-256color": termenv.ANSI256,
		"xterm": termenv.ANSI, "screen": termenv.ANSI, "linux": termenv.ANSI,
		"vt100": termenv.Ascii, "dumb": termenv.Ascii, "": termenv.Ascii,
	} {
		if got := profileFor(term); got != want {
			t.Errorf("profileFor(%q) = %v, want %v", term, got, want)
		}
	}
}

func TestArticleUsesThemeWithoutColorOnPlainTerminals(t *testing.T) {
	m := testModel().openArticle(articles[0])
	if v := m.View(); strings.Contains(v, "38;") {
		t.Fatal("a terminal without color should get no color codes")
	}
	if strings.Count(m.View(), articles[0].title) != 1 {
		t.Fatal("the article title should appear once")
	}
}

func TestBudsCopyMentionsLastSeen(t *testing.T) {
	c, _ := findCreation("Buds")
	if !strings.Contains(c.summary, "last-seen") || strings.Contains(c.summary, "never touch the database") {
		t.Fatal("Buds copy should say what Postgres keeps")
	}
}

func TestPlainTextIsWrapped(t *testing.T) {
	for _, out := range []string{aboutText(), resumeText(), projectsText(), helpText()} {
		if w := lipgloss.Width(out); w > 80 {
			t.Fatalf("plain text is %d wide:\n%s", w, out)
		}
	}
}

func TestWrapTextBreaksLongWords(t *testing.T) {
	out := model{}.wrapText("hi "+strings.Repeat("x", 50)+" there", 20)
	if lipgloss.Width(out) > 20 || strings.Count(out, "x") != 50 {
		t.Fatalf("long words should be broken, not lost:\n%s", out)
	}
}

func TestConsoleHelpKeepsItsColumns(t *testing.T) {
	out := model{}.wrapBlock(consoleHelp(), 48)
	if lipgloss.Width(out) > 48 || !strings.Contains(out, "\n"+strings.Repeat(" ", 21)) {
		t.Fatalf("wrapped descriptions should hang under their column:\n%s", out)
	}
	if got := fitList("Next.js · Yjs · Durable Objects", 20); got != "Next.js · Yjs" {
		t.Fatalf("fitList should drop whole items, got %q", got)
	}
}

func TestPrivateProjectsSayWhereInsteadOfLinking(t *testing.T) {
	m := testModel()
	m.page = pageCreations
	private := 0
	for i, c := range creations {
		m.createIndex = i
		v := m.viewCreations()
		if c.url != "" {
			continue
		}
		private++
		if !strings.Contains(v, "private repository") {
			t.Fatalf("%s should say its repository is private", c.name)
		}
	}
	if private == 0 || !strings.Contains(projectsText(), "private repository") {
		t.Fatal("expected private projects in the plain list too")
	}
}

func TestArticlesDontStrandWordsAfterHyphens(t *testing.T) {
	md := "Create a room, share the six-character code, and see your buds move on a shared map."
	out := renderMarkdown(md, 66, themes[0], termenv.Ascii)
	if strings.Contains(out, heldHyphen) || !strings.Contains(out, "six-character") {
		t.Fatalf("hyphens should come back unchanged:\n%s", out)
	}
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) != 2 || !strings.HasPrefix(lines[1], "move on") {
		t.Fatalf("expected two full lines, got %q", lines)
	}
}
