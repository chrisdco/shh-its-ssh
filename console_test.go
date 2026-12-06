package main

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func typeInto(m model, s string) model {
	for _, r := range s {
		var next tea.Model
		if r == ' ' {
			next, _ = m.Update(tea.KeyMsg{Type: tea.KeySpace})
		} else {
			next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		}
		m = next.(model)
	}
	return m
}

func press(m model, k tea.KeyType) model {
	next, _ := m.Update(tea.KeyMsg{Type: k})
	return next.(model)
}

func TestConsoleOpensFromHomeAndRunsCommands(t *testing.T) {
	m := testModel()
	m.page = pageHome
	m = typeInto(m, "/")
	if m.page != pageConsole {
		t.Fatal("/ on home should open the console")
	}
	m = press(typeInto(m, "/project vimtex"), tea.KeyEnter)
	v := m.viewConsole()
	for _, want := range []string{"Welcome to", "> /project vimtex", "VimTex", "Durable Objects"} {
		if !strings.Contains(v, want) {
			t.Fatalf("console view missing %q:\n%s", want, v)
		}
	}
}

func TestConsoleCompletionAndHistory(t *testing.T) {
	m := testModel()
	m, _ = m.openConsole()
	m = typeInto(m, "/pro")
	if s := m.console.suggestions(); len(s) != 2 {
		t.Fatalf("want /projects and /project suggested, got %d", len(s))
	}
	m = press(m, tea.KeyTab)
	if m.console.input != "/projects " {
		t.Fatalf("tab should complete the highlighted command, got %q", m.console.input)
	}
	m = press(m, tea.KeyEnter)
	if len(m.console.log) != 1 || !strings.Contains(m.console.log[0].out, "gate") {
		t.Fatal("/projects should list projects")
	}
	m = press(m, tea.KeyUp)
	if m.console.input != "/projects" {
		t.Fatalf("↑ should recall the last command, got %q", m.console.input)
	}
}

func TestConsoleExactCommandWinsOverLongerMatch(t *testing.T) {
	m := testModel()
	m, _ = m.openConsole()
	m = press(typeInto(m, "/project"), tea.KeyEnter)
	if out := m.console.log[0].out; !strings.Contains(out, "No project called") {
		t.Fatalf("enter on /project should run /project, got %q", out)
	}
}

func TestEmailInContactsAndVCard(t *testing.T) {
	if !strings.Contains(vCard(), "EMAIL;TYPE=INTERNET:"+email) || strings.Contains(vCard(), "URL:mailto:") {
		t.Fatal("vCard should carry the email as EMAIL, not URL")
	}
	if !strings.Contains(testModel().viewContacts(), email) {
		t.Fatal("contacts page should list the email")
	}
}

func TestConsoleTypingDoesNotTriggerGlobalKeys(t *testing.T) {
	m := testModel()
	m, _ = m.openConsole()
	m = typeInto(m, "the plot")
	if m.themeIndex != 0 || m.console.input != "the plot" {
		t.Fatal("typing t/p in the console must not switch theme or portrait")
	}
	m = press(m, tea.KeyEnter)
	if !strings.Contains(m.console.log[0].out, "not a chatbot") {
		t.Fatal("free text should get the friendly not-a-chatbot reply")
	}
}

func TestConsoleThemeAndEsc(t *testing.T) {
	m := testModel()
	m, _ = m.openConsole()
	m = press(typeInto(m, "/theme amber"), tea.KeyEnter)
	if themes[m.themeIndex].name != "amber" {
		t.Fatal("/theme amber should switch theme")
	}
	m = press(m, tea.KeyEsc)
	if m.page != pageHome {
		t.Fatal("esc with an empty prompt should go home")
	}
}

func TestReflectionsHiddenUntilPublished(t *testing.T) {
	saved := articles
	defer func() { articles = saved }()
	articles = []article{{title: "Draft"}}
	if strings.Contains(strings.Join(homeNav(), ","), "Reflections") {
		t.Fatal("a stub-only Reflections should be hidden")
	}
	articles = []article{{title: "Real", body: "# Real\n\nwords"}}
	if !strings.Contains(strings.Join(homeNav(), ","), "Reflections") {
		t.Fatal("Reflections should appear once an article has a body")
	}
}

func TestHomeNavByName(t *testing.T) {
	m := testModel()
	m.page = pageHome
	m.navIndex = indexOf(homeNav(), "Creations")
	m = press(m, tea.KeyEnter)
	if m.page != pageCreations {
		t.Fatal("enter on Creations should open it")
	}
	m = press(m, tea.KeyDown)
	if m.createIndex != 1 || !strings.Contains(m.viewCreations(), creations[1].summary[:20]) {
		t.Fatal("↓ should select the next project and show its summary")
	}
}

func TestSharedAddrAndProxyLimits(t *testing.T) {
	for ip, want := range map[string]bool{
		"10.1.2.3": true, "100.64.0.9": true, "127.0.0.1": true, "::1": true,
		"203.0.113.7": false, "8.8.8.8": false,
	} {
		if got := isSharedAddr(ip); got != want {
			t.Fatalf("isSharedAddr(%s) = %v", ip, got)
		}
	}
}

func TestLimiterPrunesStaleKeys(t *testing.T) {
	l := newLimiter(1, time.Minute)
	old := time.Now().Add(-2 * time.Minute)
	for i := 0; i <= maxTrackedKeys; i++ {
		l.hits[string(rune(i))+"x"] = []time.Time{old}
	}
	l.allow("fresh")
	if len(l.hits) > 2 {
		t.Fatalf("stale keys should be swept, %d left", len(l.hits))
	}
}

func TestGreetLocationDefaultsToIndia(t *testing.T) {
	t.Setenv("GREETING_TZ", "")
	if greetLocation().String() != "Asia/Kolkata" {
		t.Fatal("default greeting zone should be Asia/Kolkata")
	}
}

func TestParseReposAndAgo(t *testing.T) {
	now := time.Now()
	got := parseRepos([]ghRepo{
		{Name: "chrisdco", PushedAt: now},
		{Name: "fork", Fork: true, PushedAt: now},
		{Name: "incline", PushedAt: now.Add(-3 * time.Hour)},
	})
	if len(got) != 1 || got[0].name != "incline" {
		t.Fatalf("want only original repos, got %+v", got)
	}
	if ago(now.Add(-3*time.Hour), now) != "3h ago" || ago(now.Add(-50*time.Hour), now) != "2d ago" {
		t.Fatal("ago formatting")
	}
}

func TestProjectsAndNowCommands(t *testing.T) {
	out, code := runCommand([]string{"projects"})
	if code != 0 || !strings.Contains(out, "mint") {
		t.Fatal("projects command should list projects")
	}
	if out, _ := runCommand([]string{"now"}); !strings.Contains(out, "github.com/chrisdco") && !strings.Contains(out, "Recently") {
		t.Fatal("now should degrade gracefully offline")
	}
}
