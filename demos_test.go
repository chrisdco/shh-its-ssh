package main

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// openDemo selects a project in Creations and presses enter.
func openDemo(t *testing.T, name string) model {
	t.Helper()
	m := testModel()
	m.page = pageCreations
	for i, c := range creations {
		if c.name == name {
			m.createIndex = i
		}
	}
	m = press(m, tea.KeyEnter)
	if m.page != pageDemo {
		t.Fatalf("enter on %s should open its demo", name)
	}
	return m
}

func tickDemo(m model, n int) model {
	for i := 0; i < n; i++ {
		next, _ := m.Update(demoTickMsg{m.tickEpoch})
		m = next.(model)
	}
	return m
}

func TestFeaturedProjectsHaveDemos(t *testing.T) {
	for _, n := range []string{"VimTex", "Incline", "Buds"} {
		if demoByName(n) == demoNone {
			t.Fatalf("%s should have a demo", n)
		}
	}
	if demoByName("gate") != demoNone {
		t.Fatal("gate has no demo")
	}
	m := testModel()
	m.page = pageCreations
	m.createIndex = indexOfCreation("gate")
	if press(m, tea.KeyEnter).page != pageCreations {
		t.Fatal("enter on a project without a demo should stay put")
	}
	if !strings.Contains(m.viewCreations(), "▸ play") {
		t.Fatal("creations should mark playable projects")
	}
}

func indexOfCreation(name string) int {
	for i, c := range creations {
		if c.name == name {
			return i
		}
	}
	return -1
}

func TestVimDemoEditsSurviveCollaborator(t *testing.T) {
	m := openDemo(t, "VimTex")
	// Go to the collaborator's line and type before her caret while she types.
	m = typeInto(m, "jjji")
	m = tickDemo(m, 10) // she types 5 runes
	m = press(m, tea.KeyEsc)
	m = typeInto(m, "0ix=")
	m = press(m, tea.KeyEsc)
	m = tickDemo(m, 200)
	if !m.vim.ghostDone {
		t.Fatal("collaborator should finish her line")
	}
	line := string(m.vim.buf[m.vim.ghostRow])
	if !strings.HasPrefix(line, "x=") || !strings.Contains(line, `\int_0^1 x^2\,dx = \frac{1}{3}`) {
		t.Fatalf("both edits should be in the line, got %q", line)
	}
	if lipgloss.Width(m.View()) > m.width {
		t.Fatal("demo should fit the terminal")
	}
	m = press(typeInto(m, ":q"), tea.KeyEnter)
	if m.page != pageCreations {
		t.Fatal(":q should leave the demo")
	}
}

func TestVimDemoTypingIsNotGlobalKeys(t *testing.T) {
	m := openDemo(t, "VimTex")
	m = typeInto(m, "it")
	if m.themeIndex != 0 || m.page != pageDemo {
		t.Fatal("t typed in the demo must not switch theme")
	}
}

func TestLatexPreview(t *testing.T) {
	cases := map[string]string{
		`e^{i\pi} + 1 = 0`:    "e^(iπ) + 1 = 0",
		`\frac{1}{3}`:         "1/3",
		`\sqrt{a^2 + b^2}`:    "√(a² + b²)",
		`\sum_{n=1}^{\infty}`: "Σₙ₌₁^∞",
	}
	for in, want := range cases {
		if got := latexPreview(in); got != want {
			t.Errorf("latexPreview(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLiftDemoProgressionAndOutbox(t *testing.T) {
	m := openDemo(t, "Incline")
	// Three sets at the top of the range → add the smallest plates.
	for i := 0; i < 3; i++ {
		m = press(m, tea.KeyEnter)
	}
	if m.lift.weight != 82.5 || !strings.Contains(m.lift.advice, "add the smallest plates") {
		t.Fatalf("8+ reps on every set should progress, got %.1f %q", m.lift.weight, m.lift.advice)
	}
	if m.lift.synced != 3 || m.lift.outbox != 0 {
		t.Fatal("online sets should sync straight away")
	}
	m = press(m, tea.KeyEnter) // next session
	m = typeInto(m, "o")       // offline
	m = press(m, tea.KeyEnter)
	if m.lift.outbox != 1 || m.lift.synced != 3 {
		t.Fatal("offline sets should wait in the outbox")
	}
	m = typeInto(m, "o")
	if m.lift.outbox != 0 || m.lift.synced != 4 {
		t.Fatal("reconnecting should flush the outbox")
	}
	if !strings.Contains(m.View(), "outbox") {
		t.Fatal("view should show the outbox")
	}
}

func TestLiftDemoDeloadsAfterRepeatedMisses(t *testing.T) {
	l := newLiftDemo()
	for s := 0; s < 2; s++ {
		l.reps = 3
		for i := 0; i < liftSets; i++ {
			l.key("enter")
		}
		if s == 0 && l.weight != 80 {
			t.Fatal("one bad session should hold the weight")
		}
		l.key("enter")
	}
	if l.weight != 70 { // 90% of 80, rounded down to the plates
		t.Fatalf("two bad sessions should deload ~10%%, got %.1f", l.weight)
	}
}

func TestBudsDemoConverges(t *testing.T) {
	m := openDemo(t, "Buds")
	m = tickDemo(m, 400)
	for _, f := range m.buds.friends {
		if !f.here {
			t.Fatal("friends should reach the destination")
		}
	}
	for m.buds.you.x < m.buds.destX {
		m = press(m, tea.KeyRight)
	}
	for m.buds.you.y > m.buds.destY {
		m = press(m, tea.KeyUp)
	}
	v := m.View()
	if !m.buds.everyoneHere() || !strings.Contains(v, "Everyone's here") || !strings.Contains(v, "steps in Postgres") || !strings.Contains(v, "last spots in Postgres") {
		t.Fatalf("everyone should arrive:\n%s", v)
	}
	if m.buds.relayed == 0 {
		t.Fatal("movement should be relayed")
	}
}

func TestDemoTicksAreEpochGated(t *testing.T) {
	m := openDemo(t, "Buds")
	stale := demoTickMsg{m.tickEpoch - 1}
	if _, cmd := m.Update(stale); cmd != nil {
		t.Fatal("a stale demo tick must not reschedule")
	}
	m = press(m, tea.KeyEsc)
	if _, cmd := m.Update(demoTickMsg{m.tickEpoch}); cmd != nil {
		t.Fatal("ticks must stop once the demo closes")
	}
}

func TestConsoleDemoAndCard(t *testing.T) {
	m := testModel()
	m, _ = m.openConsole()
	m = press(typeInto(m, "/demo incline"), tea.KeyEnter)
	if m.page != pageDemo || m.demo != demoIncline {
		t.Fatal("/demo incline should open the Incline demo")
	}
	m, _ = m.openConsole()
	m = press(typeInto(m, "/card"), tea.KeyEnter)
	if out := m.console.log[len(m.console.log)-1].out; !strings.Contains(out, "█") || !strings.Contains(out, "Scan") {
		t.Fatal("/card should print the QR card")
	}
}

func TestQRCardPayload(t *testing.T) {
	if !strings.HasPrefix(mecard(), "MECARD:") || !strings.Contains(mecard(), email) {
		t.Fatal("QR payload should be a MECARD with the email")
	}
	q := qrBlock(mecard())
	lines := strings.Split(strings.TrimRight(q, "\n"), "\n")
	if len(lines) < 10 || lipgloss.Width(lines[0]) != lipgloss.Width(lines[len(lines)-1]) {
		t.Fatal("QR should be a square-ish block")
	}
}

func TestReflectionsPublished(t *testing.T) {
	if len(publishedArticles()) < 3 || !strings.Contains(strings.Join(homeNav(), ","), "Reflections") {
		t.Fatal("build notes should publish Reflections")
	}
}

func TestVimDemoLongLinesScrollInsteadOfWrapping(t *testing.T) {
	m := openDemo(t, "VimTex")
	m = typeInto(m, "A"+strings.Repeat("x", 120))
	v := m.View()
	if lipgloss.Width(v) > m.width {
		t.Fatal("a long line must not widen the demo")
	}
	if !strings.Contains(v, "…") {
		t.Fatal("the preview should truncate a long line")
	}
	if got, want := lipgloss.Height(v), lipgloss.Height(openDemo(t, "VimTex").View()); got != want {
		t.Fatalf("a long line must not wrap: height %d, want %d", got, want)
	}
}
