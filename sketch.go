package main

import "math"

// ── Sketch ────────────────────────────────────────────────────────────────────
// The default portrait: a chalk drawing worked out from the photo. Nothing here
// is specific to one face, so replacing assets/portrait.png redraws it.
//
// Three kinds of mark are found at the photo's own resolution, then drawn as
// small blocks:
//
//   - thin dark lines on lit skin (glasses, eyes, mouth): a morphological
//     closing fills them in, and what it filled is the line;
//   - broader dark shapes (brows, nostrils, shadow edges): darker than their
//     surroundings;
//   - light strands in dark hair, and the outline against the backdrop:
//     lighter than their surroundings.

// sketchInk returns how strongly each photo pixel should be drawn (0 is not at
// all, 1 is firmly) for a drawing whose dots are dot photo pixels apart, with
// dark marks and light marks separate, since they are drawn differently.
func sketchInk(src *grayImage, dot float64) (dark, light *grayImage, subject []float64) {
	w, h := src.w, src.h
	soft := gauss(src.v, w, h, 0.3*dot)
	fine := gauss(src.v, w, h, 0.6*dot)
	wide := gauss(src.v, w, h, 2.4*dot)
	backdrop := backdropMask(soft, w, h)
	closed := closing(soft, w, h, int(math.Round(0.9*dot)))

	dark = &grayImage{w: w, h: h, v: make([]float64, w*h)}
	light = &grayImage{w: w, h: h, v: make([]float64, w*h)}
	// The crop's own edges are not part of the drawing.
	edge := int(math.Ceil(1.5 * dot))
	for y := edge; y < h-edge; y++ {
		for x := edge; x < w-edge; x++ {
			i := y*w + x
			local := wide[i] + 0.12
			if wide[i] > 0.10 && !backdrop[i] {
				line := (closed[i] - soft[i]) / local
				shape := (wide[i] - fine[i]) / local
				dark.v[i] = math.Max(0, math.Max(2.4*(line-0.10), 2.6*(shape-0.12)))
			}
			if wide[i] < 0.45 {
				strand := (fine[i] - wide[i]) / local
				light.v[i] = unit(1.1 * (strand - 0.10))
			}
		}
	}
	// Between curls, the gaps are dark lines too. Drawing the strands is enough,
	// so dark marks give way where light ones crowd around them.
	for i, crowd := range gauss(light.v, w, h, 2*dot) {
		dark.v[i] *= unit(1.6 - 8*crowd)
	}
	subject = make([]float64, w*h)
	for i, empty := range backdrop {
		if !empty {
			subject[i] = 1
		}
	}
	return dark, light, gauss(subject, w, h, 0.8*dot)
}

func unit(v float64) float64 { return math.Max(0, math.Min(1, v)) }

// backdropMask marks the dark area that reaches the photo's edge. Its rim is
// not a feature: the outline is drawn from the lit side only.
func backdropMask(v []float64, w, h int) []bool {
	mask := make([]bool, len(v))
	var queue []int
	visit := func(x, y int) {
		if i := y*w + x; x >= 0 && x < w && y >= 0 && y < h && !mask[i] && v[i] < 2*blackCut {
			mask[i] = true
			queue = append(queue, i)
		}
	}
	for x := 0; x < w; x++ {
		visit(x, 0)
		visit(x, h-1)
	}
	for y := 0; y < h; y++ {
		visit(0, y)
		visit(w-1, y)
	}
	for n := 0; n < len(queue); n++ {
		x, y := queue[n]%w, queue[n]/w
		visit(x-1, y)
		visit(x+1, y)
		visit(x, y-1)
		visit(x, y+1)
	}
	return mask
}

// gauss blurs with a separable Gaussian, clamping at the edges.
func gauss(v []float64, w, h int, sigma float64) []float64 {
	r := int(math.Ceil(2.5 * sigma))
	if r < 1 {
		return v
	}
	k := make([]float64, 2*r+1)
	var sum float64
	for i := range k {
		d := float64(i - r)
		k[i] = math.Exp(-d * d / (2 * sigma * sigma))
		sum += k[i]
	}
	pass := func(in []float64, n, stride, lines, lineStride int) []float64 {
		out := make([]float64, len(in))
		for l := 0; l < lines; l++ {
			for i := 0; i < n; i++ {
				var s float64
				for j, kv := range k {
					s += kv * in[l*lineStride+clamp(i+j-r, 0, n-1)*stride]
				}
				out[l*lineStride+i*stride] = s / sum
			}
		}
		return out
	}
	return pass(pass(v, w, 1, h, w), h, w, w, 1)
}

// closing is a grayscale dilation then erosion over a disc: it fills dark
// details narrower than the disc and leaves everything else alone.
func closing(v []float64, w, h, r int) []float64 {
	var disc [][2]int
	for y := -r; y <= r; y++ {
		for x := -r; x <= r; x++ {
			if x*x+y*y <= r*r+r/2 {
				disc = append(disc, [2]int{x, y})
			}
		}
	}
	pass := func(in []float64, pick func(a, b float64) float64) []float64 {
		out := make([]float64, len(in))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				best := in[y*w+x]
				for _, d := range disc {
					best = pick(best, in[clamp(y+d[1], 0, h-1)*w+clamp(x+d[0], 0, w-1)])
				}
				out[y*w+x] = best
			}
		}
		return out
	}
	return pass(pass(v, math.Max), math.Min)
}

// quadrants lists the block glyphs by which quarters are filled: bit 0 is the
// top left, 1 the top right, 2 the bottom left, 3 the bottom right.
var quadrants = []rune(" ▘▝▀▖▌▞▛▗▚▐▜▄▙▟█")

const (
	faceTone = 0.92
	hairTone = 0.55
)

func renderSketchCells(src *grayImage, cols, rows int) [][]pcell {
	// Lines are found on square dots, two to a quarter cell, then halved in
	// height to fit the blocks.
	pw, ph := cols*2, rows*4
	dark, light, subject := sketchInk(src, float64(src.w)/float64(pw))
	face := sketchDots(dark, pw, ph)
	// Hair is texture, not lines: scatter dots by how light the strands are.
	hair := atkinson(light.resample(pw, ph), pw, ph)
	for i, lit := range outlineDots(&grayImage{w: src.w, h: src.h, v: subject}, pw, ph) {
		hair[i] = hair[i] || lit
	}
	// Dark marks among strands belong to the hair, so they share its tone.
	crowd := (&grayImage{w: light.w, h: light.h, v: gauss(light.v, light.w, light.h, 5*float64(src.w)/float64(pw))}).resample(cols, rows)
	all := make([]bool, len(face))
	// A photo cropped at the neck ends in shadow: stop just above it.
	for i := 0; i < pw*(ph-4); i++ {
		all[i] = face[i] || hair[i]
	}
	dropSpecks(all, pw, ph, 5)

	grid := make([][]pcell, rows)
	for cy := range grid {
		grid[cy] = make([]pcell, cols)
		for cx := range grid[cy] {
			quarters, features := 0, 0
			for dy := 0; dy < 4; dy++ {
				for dx := 0; dx < 2; dx++ {
					i := (cy*4+dy)*pw + cx*2 + dx
					if !all[i] {
						continue
					}
					quarters |= 1 << (dy/2*2 + dx)
					if face[i] {
						features++
					}
				}
			}
			switch {
			case quarters == 0:
				grid[cy][cx] = blank()
			case features > 0 && crowd[cy*cols+cx] < inkCrowd:
				grid[cy][cx] = pcell{ch: quadrants[quarters], fg: faceTone, bg: -1}
			default:
				grid[cy][cx] = pcell{ch: quadrants[quarters], fg: hairTone, bg: -1}
			}
		}
	}
	return grid
}

const (
	inkMin   = 0.30 // weakest ink that can be part of a line
	inkCrowd = 0.05 // light ink nearby from which a mark counts as hair
	inkSolid = 0.62 // ink this strong is drawn even inside a broad shape
)

// sketchDots turns ink into w×h dots. A dot is drawn if its ink reaches inkSolid,
// or if it is the crest of a line in some direction, which draws lines one dot
// wide instead of smudged.
func sketchDots(ink *grayImage, w, h int) []bool {
	// Averaging would wash out lines thinner than a dot, so weight each dot
	// towards the strongest ink under it (a cubic mean).
	cubed := &grayImage{w: ink.w, h: ink.h, v: make([]float64, len(ink.v))}
	for i, v := range ink.v {
		cubed.v[i] = v * v * v
	}
	v := cubed.resample(w, h)
	for i := range v {
		v[i] = math.Cbrt(v[i])
	}
	at := func(x, y int) float64 {
		if x < 0 || x >= w || y < 0 || y >= h {
			return 0
		}
		return v[y*w+x]
	}
	on := make([]bool, len(v))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := at(x, y)
			crest := c >= at(x-1, y) && c > at(x+1, y) || c >= at(x, y-1) && c > at(x, y+1)
			on[y*w+x] = c >= inkSolid || c >= inkMin && crest
		}
	}
	return on
}

// outlineDots draws the edge of the subject, one dot wide, on its lit side.
func outlineDots(subject *grayImage, w, h int) []bool {
	v := subject.resample(w, h)
	on := make([]bool, len(v))
	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			i := y*w + x
			on[i] = v[i] >= 0.5 && math.Min(math.Min(v[i-1], v[i+1]), math.Min(v[i-w], v[i+w])) < 0.5
		}
	}
	return on
}

// dropSpecks clears groups of fewer than min touching dots.
func dropSpecks(on []bool, w, h, min int) {
	seen := make([]bool, len(on))
	for start := range on {
		if !on[start] || seen[start] {
			continue
		}
		group := []int{start}
		seen[start] = true
		for i := 0; i < len(group); i++ {
			x, y := group[i]%w, group[i]/w
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					nx, ny := x+dx, y+dy
					if nx < 0 || nx >= w || ny < 0 || ny >= h {
						continue
					}
					if n := ny*w + nx; on[n] && !seen[n] {
						seen[n] = true
						group = append(group, n)
					}
				}
			}
		}
		if len(group) < min {
			for _, i := range group {
				on[i] = false
			}
		}
	}
}
