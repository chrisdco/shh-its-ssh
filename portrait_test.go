package main

import (
	"io"
	"os"
	"regexp"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

func TestPortraitRendersAtRequestedHeight(t *testing.T) {
	tint := parseHex("#d4d4d4")
	for _, style := range []portraitStyle{portraitPhoto, portraitDither, portraitASCII} {
		for _, rows := range []int{12, 18, 24} {
			out := renderPortrait(style, rows, termenv.TrueColor, tint)
			if got := lipgloss.Height(out); got != rows {
				t.Fatalf("%v rows=%d: height %d", style, rows, got)
			}
			cols, _ := portraitSize(rows)
			if got := lipgloss.Width(out); got > cols || got < cols-4 {
				t.Fatalf("%v rows=%d: width %d, want ~%d", style, rows, got, cols)
			}
		}
	}
}

func TestPortraitIsMonochromeInTextColor(t *testing.T) {
	// Every color emitted must be a shade of the tint: r:g:b stays in the
	// tint's proportions (here a pure gray, so r == g == b).
	out := renderPortrait(portraitPhoto, 20, termenv.TrueColor, [3]uint8{200, 200, 200})
	if !strings.ContainsAny(out, "▀▄▌▐█") {
		t.Fatal("photo mode should use block glyphs")
	}
	re := regexp.MustCompile(`[34]8;2;(\d+);(\d+);(\d+)`)
	ms := re.FindAllStringSubmatch(out, -1)
	if len(ms) == 0 {
		t.Fatal("expected truecolor shades")
	}
	for _, m := range ms {
		if m[1] != m[2] || m[2] != m[3] {
			t.Fatalf("non-monochrome color %v", m[0])
		}
	}
}

func TestPortraitStylesUseTheirGlyphs(t *testing.T) {
	tint := parseHex("#d4d4d4")
	dither := renderPortrait(portraitDither, 20, termenv.TrueColor, tint)
	if !strings.ContainsAny(dither, "⣿⠁⠂⠄⡀⢀") {
		t.Fatal("dither mode should use braille")
	}
	ascii := renderPortrait(portraitASCII, 20, termenv.Ascii, tint)
	if strings.Contains(ascii, "[") || !strings.ContainsAny(ascii, "@#%&8") {
		t.Fatal("ascii mode should be plain density characters")
	}
}

func TestPortraitDegradesWithoutColor(t *testing.T) {
	// 16-color and plain terminals can't carry a shaded photo: fall back to the
	// dither, and emit no escape codes at all for Ascii.
	out := renderPortrait(portraitPhoto, 16, termenv.Ascii, [3]uint8{})
	if strings.Contains(out, "[") {
		t.Fatal("ascii profile must not emit escape codes")
	}
	if strings.ContainsAny(out, "▀▄") {
		t.Fatal("photo should fall back to braille on a mono terminal")
	}
}

func TestHomeShowsPortraitWhenRoomy(t *testing.T) {
	m := testModel() // 120x40
	if strings.ContainsAny(m.viewHome(), "⠁⠂⠄⡀⢀⣿") {
		t.Fatal("the portrait should be off by default")
	}
	m.portrait = portraitPhoto
	if !strings.ContainsAny(m.viewHome(), "⠁⠂⠄⡀⢀⣿") {
		t.Fatal("expected portrait on a 120x40 terminal")
	}
	m.width = 80
	if strings.ContainsAny(m.viewHome(), "⣿") {
		t.Fatal("portrait should be dropped on a narrow terminal")
	}
	// Nothing on screen may exceed the terminal.
	for _, w := range []int{100, 120, 160} {
		m.width = w
		if got := lipgloss.Width(m.View()); got > w {
			t.Fatalf("width %d: home renders %d wide", w, got)
		}
	}
}

func TestPortraitToggleKey(t *testing.T) {
	m := testModel()
	m.page = pageHome
	next, _ := m.Update(keyMsg("p"))
	if next.(model).portrait != portraitPhoto {
		t.Fatal("p should turn the portrait on")
	}
	next, _ = next.(model).Update(keyMsg("p"))
	if next.(model).portrait != portraitDither {
		t.Fatal("p should switch to the dither portrait")
	}
	next, _ = next.(model).Update(keyMsg("p"))
	if next.(model).portrait != portraitASCII {
		t.Fatal("p should then switch to ascii")
	}
	next, _ = next.(model).Update(keyMsg("p"))
	if next.(model).portrait != portraitOff {
		t.Fatal("p should then turn it off again")
	}
}

// TestDumpHome writes the truecolor home screen to $HOME_DUMP for eyeballing.
func TestDumpHome(t *testing.T) {
	path := os.Getenv("HOME_DUMP")
	if path == "" {
		t.Skip("set HOME_DUMP to write a preview")
	}
	r := lipgloss.NewRenderer(io.Discard)
	r.SetColorProfile(termenv.TrueColor)
	m := testModel()
	m.renderer = r
	m.styles = makeStyles(r, themes[0])
	m.page = pageHome
	m.frame = 30
	c := m
	c, _ = c.openConsole()
	c = press(typeInto(c, "/help"), tea.KeyEnter)
	c = press(typeInto(c, "/project gate"), tea.KeyEnter)
	c = typeInto(c, "/pr")
	if err := os.WriteFile(path+".console", []byte(c.viewConsole()), 0o644); err != nil {
		t.Fatal(err)
	}
	c.createIndex = 3
	if err := os.WriteFile(path+".creations", []byte(c.viewCreations()), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, st := range []portraitStyle{portraitOff, portraitPhoto, portraitDither, portraitASCII} {
		m.portrait = st
		if err := os.WriteFile(path+"."+st.String(), []byte(m.viewHome()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
