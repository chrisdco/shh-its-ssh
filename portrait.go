package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/png"
	"math"
	"strings"
	"sync"

	"github.com/muesli/termenv"
)

// ── Portrait ──────────────────────────────────────────────────────────────────
// The portrait is rendered at runtime from an embedded grayscale tone map
// (assets/portrait.png, made from any photo by tools/portrait). It is drawn in
// the active theme's *text* color, so it reads as part of the page rather than a
// pasted picture. Rendering at runtime lets it fit the visitor's window, follow the
// theme, and degrade to whatever their terminal supports.
//
// "p" on the home page cycles the styles, then off (a moon takes its place):
//
//   - portraitSketch: the default, a chalk drawing in braille (sketch.go).
//   - portraitPhoto: each cell is sampled as a 4×8 grid and the best-fitting
//     block glyph (halves, quadrants, eighths) is chosen with a two-tone
//     least-squares fit — the idea that makes chafa look sharp — then both
//     tones are shades of the text color. Needs 256 colors or better.
//   - portraitDither: Atkinson-dithered braille (2×4 dots per cell).
//   - portraitASCII: classic character-density art. Works literally everywhere.

//go:embed assets/portrait.png
var portraitPNG []byte

type portraitStyle int

const (
	portraitSketch portraitStyle = iota
	portraitPhoto
	portraitDither
	portraitASCII
	portraitOff
	numPortraitStyles
)

func (s portraitStyle) String() string {
	switch s {
	case portraitSketch:
		return "sketch"
	case portraitOff:
		return "off"
	case portraitPhoto:
		return "photo"
	case portraitDither:
		return "dither"
	default:
		return "ascii"
	}
}

// blackCut is the tone below which a pixel counts as backdrop: it is left empty
// so the subject floats on the visitor's own terminal background.
const blackCut = 0.05

// grayImage is the decoded tone map, values in [0,1].
type grayImage struct {
	w, h int
	v    []float64
}

var (
	portraitOnce sync.Once
	portraitSrc  *grayImage
)

func loadPortrait() *grayImage {
	portraitOnce.Do(func() {
		img, err := png.Decode(bytes.NewReader(portraitPNG))
		if err != nil {
			return
		}
		portraitSrc = toGray(img)
	})
	return portraitSrc
}

func toGray(img image.Image) *grayImage {
	b := img.Bounds()
	g := &grayImage{w: b.Dx(), h: b.Dy(), v: make([]float64, b.Dx()*b.Dy())}
	for y := 0; y < g.h; y++ {
		for x := 0; x < g.w; x++ {
			r, gr, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			g.v[y*g.w+x] = (0.299*float64(r) + 0.587*float64(gr) + 0.114*float64(bl)) / 65535
		}
	}
	return g
}

// resample box-filters the image to w×h (exact area average).
func (g *grayImage) resample(w, h int) []float64 {
	out := make([]float64, w*h)
	sx, sy := float64(g.w)/float64(w), float64(g.h)/float64(h)
	for y := 0; y < h; y++ {
		y0, y1 := float64(y)*sy, float64(y+1)*sy
		for x := 0; x < w; x++ {
			x0, x1 := float64(x)*sx, float64(x+1)*sx
			var acc, wsum float64
			for py := int(y0); py < int(math.Ceil(y1)) && py < g.h; py++ {
				fy := math.Min(y1, float64(py+1)) - math.Max(y0, float64(py))
				for px := int(x0); px < int(math.Ceil(x1)) && px < g.w; px++ {
					fx := math.Min(x1, float64(px+1)) - math.Max(x0, float64(px))
					acc += g.v[py*g.w+px] * fx * fy
					wsum += fx * fy
				}
			}
			if wsum > 0 {
				out[y*w+x] = acc / wsum
			}
		}
	}
	return out
}

// portraitSize picks a cell size for at most maxRows rows, keeping the photo's
// aspect ratio (terminal cells are roughly twice as tall as they are wide).
func portraitSize(maxRows int) (cols, rows int) {
	src := loadPortrait()
	if src == nil {
		return 0, 0
	}
	rows = clamp(maxRows, 10, 26)
	cols = int(math.Round(float64(rows) * 2 * float64(src.w) / float64(src.h) * 1.02))
	return cols, rows
}

// sharpen applies an unsharp mask (two 3×3 box passes ≈ a small Gaussian), so
// eyes and the glasses' rims stay crisp at terminal resolution.
func sharpen(v []float64, w, h int, amount float64) {
	blur := boxBlur(boxBlur(v, w, h), w, h)
	for i := range v {
		if v[i] < blackCut {
			continue // don't let halos creep into the backdrop
		}
		v[i] = math.Max(0, math.Min(1, v[i]+amount*(v[i]-blur[i])))
	}
}

func boxBlur(v []float64, w, h int) []float64 {
	out := make([]float64, len(v))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var s, n float64
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					xx, yy := x+dx, y+dy
					if xx >= 0 && xx < w && yy >= 0 && yy < h {
						s += v[yy*w+xx]
						n++
					}
				}
			}
			out[y*w+x] = s / n
		}
	}
	return out
}

// ── Cell grid ─────────────────────────────────────────────────────────────────

// pcell is one terminal cell. fg/bg are tones in [0,1] that become shades of
// the tint color; a negative tone means "no color" (terminal default).
type pcell struct {
	ch     rune
	fg, bg float64
}

func blank() pcell { return pcell{ch: ' ', fg: -1, bg: -1} }

// ── Photo: best-fit block glyphs, two tones per cell ──────────────────────────

const subW, subH = 4, 8

type glyph struct {
	ch   rune
	mask [subH][subW]bool // true = foreground pixel
}

var blockGlyphs = buildGlyphs()

func buildGlyphs() []glyph {
	mk := func(ch rune, f func(x, y int) bool) glyph {
		g := glyph{ch: ch}
		for y := 0; y < subH; y++ {
			for x := 0; x < subW; x++ {
				g.mask[y][x] = f(x, y)
			}
		}
		return g
	}
	top := func(y int) bool { return y < subH/2 }
	left := func(x int) bool { return x < subW/2 }
	gs := []glyph{
		mk('█', func(x, y int) bool { return true }),
		mk('▀', func(x, y int) bool { return top(y) }),
		mk('▌', func(x, y int) bool { return left(x) }),
		mk('▘', func(x, y int) bool { return top(y) && left(x) }),
		mk('▝', func(x, y int) bool { return top(y) && !left(x) }),
		mk('▖', func(x, y int) bool { return !top(y) && left(x) }),
		mk('▗', func(x, y int) bool { return !top(y) && !left(x) }),
		mk('▚', func(x, y int) bool { return top(y) == left(x) }),
	}
	// Lower eighths and left fractions give sub-cell precision along edges.
	for i, ch := range []rune{'▁', '▂', '▃', '▅', '▆', '▇'} {
		n := []int{1, 2, 3, 5, 6, 7}[i]
		gs = append(gs, mk(ch, func(x, y int) bool { return y >= subH-n }))
	}
	return append(gs,
		mk('▎', func(x, y int) bool { return x < 1 }),
		mk('▊', func(x, y int) bool { return x < 3 }),
	)
}

// complement maps a glyph to its inverse, so a dark foreground region can be
// left empty by drawing the other glyph with the lit region as foreground.
var complement = map[rune]rune{
	'▀': '▄', '▌': '▐', '▘': '▟', '▝': '▙', '▖': '▜', '▗': '▛', '▚': '▞',
}

func renderPhotoCells(src *grayImage, cols, rows int) [][]pcell {
	pw, ph := cols*subW, rows*subH
	px := src.resample(pw, ph)
	sharpen(px, pw, ph, 0.6)
	grid := make([][]pcell, rows)
	var sub [subH][subW]float64
	for cy := 0; cy < rows; cy++ {
		grid[cy] = make([]pcell, cols)
		for cx := 0; cx < cols; cx++ {
			bright := false
			for y := 0; y < subH; y++ {
				for x := 0; x < subW; x++ {
					v := px[(cy*subH+y)*pw+cx*subW+x]
					sub[y][x] = v
					bright = bright || v >= blackCut
				}
			}
			if !bright {
				grid[cy][cx] = blank()
				continue
			}
			grid[cy][cx] = fitCell(&sub)
		}
	}
	return grid
}

// fitCell tries every glyph, gives each region its mean tone, and keeps the
// glyph with the smallest squared error.
func fitCell(sub *[subH][subW]float64) pcell {
	bestErr := math.Inf(1)
	best := blank()
	for gi := range blockGlyphs {
		g := &blockGlyphs[gi]
		var fs, bs, fn, bn float64
		for y := 0; y < subH; y++ {
			for x := 0; x < subW; x++ {
				if g.mask[y][x] {
					fs += sub[y][x]
					fn++
				} else {
					bs += sub[y][x]
					bn++
				}
			}
		}
		fm, bm := -1.0, -1.0
		if fn > 0 {
			fm = fs / fn
		}
		if bn > 0 {
			bm = bs / bn
		}
		var e float64
		for y := 0; y < subH; y++ {
			for x := 0; x < subW; x++ {
				m := bm
				if g.mask[y][x] {
					m = fm
				}
				d := sub[y][x] - m
				e += d * d
			}
		}
		if e < bestErr-1e-12 {
			bestErr = e
			best = toneCell(g.ch, fm, bm)
		}
	}
	return best
}

// toneCell turns a fitted glyph into a cell, leaving near-black regions empty
// (terminal background) instead of painting them a dark shade.
func toneCell(ch rune, fm, bm float64) pcell {
	fLit, bLit := fm >= blackCut, bm >= blackCut
	switch {
	case !fLit && !bLit:
		return blank()
	case fLit && bLit:
		return pcell{ch: ch, fg: fm, bg: bm}
	case fLit:
		return pcell{ch: ch, fg: fm, bg: -1}
	default:
		if inv, ok := complement[ch]; ok {
			return pcell{ch: inv, fg: bm, bg: -1}
		}
		return blank()
	}
}

// ── Dither: Atkinson-dithered braille ─────────────────────────────────────────

// brailleBit maps a dot at (x,y) within a 2×4 braille cell to its bit.
var brailleBit = [4][2]rune{{0x01, 0x08}, {0x02, 0x10}, {0x04, 0x20}, {0x40, 0x80}}

func renderDitherCells(src *grayImage, cols, rows int) [][]pcell {
	pw, ph := cols*2, rows*4
	lum := src.resample(pw, ph)
	sharpen(lum, pw, ph, 1.2)
	// S-curve for punchy midtones; the backdrop stays at zero.
	sig := func(v float64) float64 { return 1 / (1 + math.Exp(-6*(v-0.45))) }
	s0, s1 := sig(0), sig(1)
	for i, v := range lum {
		if v < blackCut {
			lum[i] = 0
			continue
		}
		lum[i] = (sig(v) - s0) / (s1 - s0)
	}

	on := atkinson(lum, pw, ph)
	grid := make([][]pcell, rows)
	for cy := range grid {
		grid[cy] = make([]pcell, cols)
		for cx := range grid[cy] {
			grid[cy][cx] = brailleCell(on, pw, cx, cy)
		}
	}
	return grid
}

// atkinson dithers tones to dots, in place. Error is never pushed into empty
// (zero) areas, so the backdrop stays clean.
func atkinson(v []float64, w, h int) []bool {
	on := make([]bool, len(v))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := y*w + x
			old := v[i]
			nv := 0.0
			if old >= 0.5 {
				nv = 1
				on[i] = true
			}
			e := (old - nv) / 8
			for _, d := range [][2]int{{1, 0}, {2, 0}, {-1, 1}, {0, 1}, {1, 1}, {0, 2}} {
				xx, yy := x+d[0], y+d[1]
				if xx >= 0 && xx < w && yy < h && v[yy*w+xx] > 0 {
					v[yy*w+xx] += e
				}
			}
		}
	}
	return on
}

// brailleCell packs a 2×4 block of dots into one character.
func brailleCell(on []bool, pw, cx, cy int) pcell {
	var bits rune
	for dy := 0; dy < 4; dy++ {
		for dx := 0; dx < 2; dx++ {
			if on[(cy*4+dy)*pw+cx*2+dx] {
				bits |= brailleBit[dy][dx]
			}
		}
	}
	if bits == 0 {
		return blank()
	}
	return pcell{ch: 0x2800 + bits, fg: 1, bg: -1}
}

// ── ASCII: character density, error-diffused ──────────────────────────────────

// asciiRamp runs from sparse to dense glyph coverage. A short ramp reads far
// cleaner than a 70-glyph one: neighbouring cells stop flickering between
// unrelated shapes.
const asciiRamp = " .:-=+*#%@"

func renderASCIICells(src *grayImage, cols, rows int) [][]pcell {
	// Average each cell over a 2×4 patch first, then sharpen: characters lose
	// more detail than blocks do.
	lum := src.resample(cols, rows)
	sharpen(lum, cols, rows, 1.0)
	ramp := []rune(asciiRamp)
	levels := float64(len(ramp) - 1)
	grid := make([][]pcell, rows)
	for y := 0; y < rows; y++ {
		grid[y] = make([]pcell, cols)
		for x := 0; x < cols; x++ {
			v := lum[y*cols+x]
			idx := int(math.Round(math.Max(0, math.Min(1, v)) * levels))
			if v < blackCut || idx == 0 {
				grid[y][x] = blank()
				continue
			}
			// Density carries the shape; a matching shade of the text color
			// (where the terminal has one) carries the light.
			grid[y][x] = pcell{ch: ramp[idx], fg: 0.35 + 0.65*v, bg: -1}
		}
	}
	return grid
}

// ── Output ────────────────────────────────────────────────────────────────────

// shade scales the tint by a tone, quantized to 48 steps so neighbouring cells
// often share a color (shorter output, fewer escape codes over SSH).
func shade(tint [3]uint8, tone float64) string {
	t := math.Round(math.Max(0, math.Min(1, tone))*48) / 48
	return fmt.Sprintf("#%02x%02x%02x",
		uint8(math.Round(float64(tint[0])*t)),
		uint8(math.Round(float64(tint[1])*t)),
		uint8(math.Round(float64(tint[2])*t)))
}

// cellsToANSI serialises a grid for a color profile, emitting an SGR code only
// when a cell's colors differ from the previous one. With the Ascii profile it
// emits bare glyphs.
func cellsToANSI(grid [][]pcell, p termenv.Profile, tint [3]uint8) string {
	var b strings.Builder
	for y, row := range grid {
		var cur string
		for _, c := range row {
			var seq string
			if p != termenv.Ascii && c.ch != ' ' {
				var parts []string
				if c.fg >= 0 {
					parts = append(parts, p.Color(shade(tint, c.fg)).Sequence(false))
				}
				if c.bg >= 0 {
					parts = append(parts, p.Color(shade(tint, c.bg)).Sequence(true))
				}
				seq = strings.Join(parts, ";")
			}
			if seq != cur {
				b.WriteString("\x1b[0m")
				if seq != "" {
					b.WriteString("\x1b[" + seq + "m")
				}
				cur = seq
			}
			b.WriteRune(c.ch)
		}
		if cur != "" {
			b.WriteString("\x1b[0m")
		}
		if y < len(grid)-1 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

type portraitKey struct {
	style   portraitStyle
	rows    int
	profile termenv.Profile
	tint    [3]uint8
}

var portraitCache sync.Map // portraitKey → string

// effectiveStyle maps a requested style to one the terminal can show well:
// 16 colors can't carry a shaded photo, so it falls back to the dither.
func effectiveStyle(style portraitStyle, p termenv.Profile) portraitStyle {
	if style == portraitPhoto && (p == termenv.Ascii || p == termenv.ANSI) {
		return portraitDither
	}
	return style
}

// renderPortrait returns the portrait in the given style, at most maxRows tall,
// tinted with the text color. Results are cached: the home page redraws often.
func renderPortrait(style portraitStyle, maxRows int, p termenv.Profile, tint [3]uint8) string {
	style = effectiveStyle(style, p)
	cols, rows := portraitSize(maxRows)
	key := portraitKey{style, rows, p, tint}
	if v, ok := portraitCache.Load(key); ok {
		return v.(string)
	}
	src := loadPortrait()
	if src == nil {
		return ""
	}
	var grid [][]pcell
	switch style {
	case portraitSketch:
		grid = renderSketchCells(src, cols, rows)
	case portraitPhoto:
		grid = renderPhotoCells(src, cols, rows)
	case portraitDither:
		grid = renderDitherCells(src, cols, rows)
	default:
		grid = renderASCIICells(src, cols, rows)
	}
	out := cellsToANSI(grid, p, tint)
	portraitCache.Store(key, out)
	return out
}

// parseHex converts "#rrggbb" to RGB; malformed input yields white.
func parseHex(s string) [3]uint8 {
	var r, g, b uint8
	if _, err := fmt.Sscanf(strings.TrimPrefix(s, "#"), "%02x%02x%02x", &r, &g, &b); err != nil {
		return [3]uint8{255, 255, 255}
	}
	return [3]uint8{r, g, b}
}
