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
	for _, style := range []portraitStyle{portraitSketch, portraitPhoto, portraitDither, portraitASCII} {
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
	const blocks = "▘▝▀▖▌▞▛▗▚▐▜▄▙▟█"
	m := testModel() // 120x40
	m.page = pageHome
	if m.portrait != portraitSketch || !strings.ContainsAny(m.viewHome(), blocks) {
		t.Fatal("the sketch should be on the home page by default")
	}
	for _, st := range []portraitStyle{portraitSketch, portraitPhoto, portraitDither, portraitASCII, portraitOff} {
		m.portrait = st
		for _, size := range [][2]int{{80, 24}, {84, 30}, {100, 30}, {120, 40}, {160, 50}} {
			m.width, m.height = size[0], size[1]
			v := m.View()
			if w, h := lipgloss.Width(v), lipgloss.Height(v); w > size[0] || h > size[1] {
				t.Fatalf("%v at %v: home renders %dx%d", st, size, w, h)
			}
			if !strings.Contains(v, "Creations") || !strings.Contains(v, "quit") {
				t.Fatalf("%v at %v: home lost its tabs or hints", st, size)
			}
		}
	}
	m.portrait, m.width, m.height = portraitSketch, 60, 40
	if strings.ContainsAny(m.viewHome(), blocks) {
		t.Fatal("portrait should be dropped on a narrow terminal")
	}
}

// The sketch has to work for whatever photo is embedded, so check it on a
// made-up face: a lit oval on black with one dark line across it.
func TestSketchDrawsOutlineAndFeatures(t *testing.T) {
	src := &grayImage{w: 320, h: 352, v: make([]float64, 320*352)}
	for y := 0; y < src.h; y++ {
		for x := 0; x < src.w; x++ {
			dx, dy := float64(x-160)/110, float64(y-176)/140
			if dx*dx+dy*dy < 1 {
				src.v[y*src.w+x] = 0.7
			}
			if y >= 150 && y < 153 && x > 100 && x < 220 {
				src.v[y*src.w+x] = 0.1
			}
		}
	}
	grid := renderSketchCells(src, 40, 22)
	var face, outline, inside int
	for y, row := range grid {
		for x, c := range row {
			switch {
			case c.ch == ' ':
			case c.fg == faceTone:
				face++
			default:
				outline++
			}
			if y >= 13 && y <= 16 && x >= 14 && x <= 26 && c.ch != ' ' {
				inside++
			}
		}
	}
	if face < 10 || outline < 30 || inside != 0 {
		t.Fatalf("face=%d outline=%d plain skin=%d", face, outline, inside)
	}
	for _, c := range grid[0] {
		if c.ch != ' ' {
			t.Fatal("the backdrop should stay empty")
		}
	}
}

func TestMoonStandsInForThePortrait(t *testing.T) {
	m := testModel()
	if strings.Contains(m.viewHome(), "'._  _.'") {
		t.Fatal("no moon beside the portrait")
	}
	m.portrait = portraitOff
	if !strings.Contains(m.viewHome(), "'._  _.'") {
		t.Fatal("the moon should show when the portrait is off")
	}
}

func TestPortraitToggleKey(t *testing.T) {
	m := testModel()
	m.page = pageHome
	for _, want := range []portraitStyle{portraitPhoto, portraitDither, portraitASCII, portraitOff, portraitSketch} {
		next, _ := m.Update(keyMsg("p"))
		m = next.(model)
		if m.portrait != want {
			t.Fatalf("p gave %v, want %v", m.portrait, want)
		}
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
	for _, st := range []portraitStyle{portraitSketch, portraitPhoto, portraitDither, portraitASCII, portraitOff} {
		m.portrait = st
		if err := os.WriteFile(path+"."+st.String(), []byte(m.viewHome()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
