// Command portrait turns a photo into the tone map the home page draws from.
//
//	go run ./tools/portrait [-crop left,top,right,bottom] photo.jpg
//
// It writes assets/portrait.png; rebuild and the new face is on the home page.
// Works best with a head-and-shoulders photo, lit from one side, on a dark
// backdrop. Crop it to the head: the drawing is only about 40 characters wide.
package main

import (
	"flag"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"log"
	"math"
	"os"
	"sort"
)

const (
	outWidth   = 320  // the renderer never samples finer than this
	blackPoint = 0.10 // tones below this become the empty backdrop
	gamma      = 0.9
)

func main() {
	log.SetFlags(0)
	crop := flag.String("crop", "", "left,top,right,bottom in photo pixels (default: the whole photo)")
	out := flag.String("o", "assets/portrait.png", "output file")
	flag.Parse()
	if flag.NArg() != 1 {
		log.Fatal("usage: go run ./tools/portrait [-crop left,top,right,bottom] photo.jpg")
	}
	f, err := os.Open(flag.Arg(0))
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		log.Fatal(err)
	}
	r := img.Bounds()
	if *crop != "" {
		var x0, y0, x1, y1 int
		if _, err := fmt.Sscanf(*crop, "%d,%d,%d,%d", &x0, &y0, &x1, &y1); err != nil {
			log.Fatalf("bad -crop %q: want left,top,right,bottom", *crop)
		}
		r = image.Rect(x0, y0, x1, y1).Add(r.Min).Intersect(r)
	}
	if r.Dx() < 40 || r.Dy() < 40 {
		log.Fatal("the crop is empty or too small")
	}
	tone := toneMap(img, r)
	o, err := os.Create(*out)
	if err != nil {
		log.Fatal(err)
	}
	if err := png.Encode(o, tone); err != nil {
		log.Fatal(err)
	}
	if err := o.Close(); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("wrote %s (%dx%d)\n", *out, tone.Rect.Dx(), tone.Rect.Dy())
}

// toneMap shrinks the crop to outWidth and stretches its light to full range.
func toneMap(img image.Image, r image.Rectangle) *image.Gray {
	w := min(outWidth, r.Dx())
	h := int(math.Round(float64(r.Dy()) * float64(w) / float64(r.Dx())))
	v := make([]float64, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var sum, n float64
			for py := y * r.Dy() / h; py < max((y+1)*r.Dy()/h, y*r.Dy()/h+1); py++ {
				for px := x * r.Dx() / w; px < max((x+1)*r.Dx()/w, x*r.Dx()/w+1); px++ {
					sum += light(img.At(r.Min.X+px, r.Min.Y+py))
					n++
				}
			}
			v[y*w+x] = math.Pow(math.Max(0, sum/n-blackPoint)/(1-blackPoint), gamma)
		}
	}
	sorted := append([]float64(nil), v...)
	sort.Float64s(sorted)
	white := math.Max(0.01, sorted[len(sorted)*997/1000])
	g := image.NewGray(image.Rect(0, 0, w, h))
	for i, t := range v {
		g.Pix[i] = uint8(math.Round(255 * math.Min(1, t/white)))
	}
	return g
}

// light mixes the brightest channel with the mean, so a face lit by colored
// light keeps detail on both sides.
func light(c color.Color) float64 {
	r, g, b, _ := c.RGBA()
	return (0.55*float64(max(r, g, b)) + 0.45*float64(r+g+b)/3) / 65535
}
