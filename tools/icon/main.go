// Command icon generates Rigo's original artwork: an ivory R above a warm
// writing line on a dark blue tile. No fonts or other assets are used.
//
//	go run ./tools/icon                  # refresh the tracked artwork
//	go run ./tools/icon -png-dir <path>  # generate PNG sizes for packaging
package main

import (
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
)

const size = 1024
const ss = 4 // supersampling factor for anti-aliasing

var (
	inkTop    = color.RGBA{0x22, 0x40, 0x53, 0xff}
	inkBottom = color.RGBA{0x12, 0x21, 0x37, 0xff}
	paper     = color.RGBA{0xff, 0xf6, 0xe4, 0xff}
	accent    = color.RGBA{0xff, 0xc4, 0x77, 0xff}
)

func roundedRect(x, y, x0, y0, x1, y1, r float64) bool {
	if x < x0 || x > x1 || y < y0 || y > y1 {
		return false
	}
	cx := math.Min(math.Max(x, x0+r), x1-r)
	cy := math.Min(math.Max(y, y0+r), y1-r)
	dx, dy := x-cx, y-cy
	return dx*dx+dy*dy <= r*r
}

// bowl draws the D-shaped outer and inner contours of the monogram.
func bowl(x, y, left, shoulder, radius float64) bool {
	dy := y - 416
	if x < left || math.Abs(dy) > radius {
		return false
	}
	dx := math.Max(0, x-shoulder)
	return dx*dx+dy*dy <= radius*radius
}

func leg(x, y float64) bool {
	const dx, dy = 131, 155
	px, py := x-516, y-519
	t := math.Min(1, math.Max(0, (px*dx+py*dy)/(dx*dx+dy*dy)))
	px, py = px-t*dx, py-t*dy
	return px*px+py*py <= 50*50
}

func sample(x, y float64) color.RGBA {
	if !roundedRect(x, y, 48, 48, 976, 976, 216) {
		return color.RGBA{}
	}
	if roundedRect(x, y, 310, 762, 554, 830, 34) {
		return accent
	}
	if roundedRect(x, y, 310, 268, 410, 724, 50) || leg(x, y) ||
		(bowl(x, y, 360, 553, 148) && !bowl(x, y, 410, 553, 50)) {
		return paper
	}
	// The SVG uses the same vertical gradient across the tile.
	t := (y - 48) / 928
	mix := func(a, b uint8) uint8 { return uint8(math.Round(float64(a)*(1-t) + float64(b)*t)) }
	return color.RGBA{mix(inkTop.R, inkBottom.R), mix(inkTop.G, inkBottom.G), mix(inkTop.B, inkBottom.B), 255}
}

func render(n int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	scale := float64(size) / float64(n)
	for py := 0; py < n; py++ {
		for px := 0; px < n; px++ {
			var r, g, b, a int
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					x := (float64(px) + (float64(sx)+0.5)/ss) * scale
					y := (float64(py) + (float64(sy)+0.5)/ss) * scale
					c := sample(x, y)
					r, g, b, a = r+int(c.R), g+int(c.G), b+int(c.B), a+int(c.A)
				}
			}
			// RGBA is premultiplied: average transparent samples too, so the
			// corners blend without a bright fringe on dark taskbars.
			const total = ss * ss
			img.SetRGBA(px, py, color.RGBA{uint8(r / total), uint8(g / total), uint8(b / total), uint8(a / total)})
		}
	}
	return img
}

const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1024 1024" role="img" aria-label="Rigo">
  <defs>
    <linearGradient id="tile" x2="0" y2="1">
      <stop stop-color="#224053"/>
      <stop offset="1" stop-color="#122137"/>
    </linearGradient>
  </defs>
  <rect x="48" y="48" width="928" height="928" rx="216" fill="url(#tile)"/>
  <g fill="#fff6e4">
    <rect x="310" y="268" width="100" height="456" rx="50"/>
    <path fill-rule="evenodd" d="M360 268H553a148 148 0 0 1 0 296H360ZM410 366H553a50 50 0 0 1 0 100H410Z"/>
    <path d="m516 519 131 155" fill="none" stroke="#fff6e4" stroke-width="100" stroke-linecap="round"/>
  </g>
  <rect x="310" y="762" width="244" height="68" rx="34" fill="#ffc477"/>
</svg>
`

func main() {
	pngDir := flag.String("png-dir", "", "generate only the PNG sizes in this directory")
	flag.Parse()
	dir := *pngDir
	if dir == "" {
		dir = "icons"
		imgDir := filepath.Join("web", "static", "img")
		must(os.MkdirAll(imgDir, 0o755))
		must(os.WriteFile(filepath.Join(imgDir, "rigo.svg"), []byte(svg), 0o644))
	}
	must(os.MkdirAll(dir, 0o755))
	for _, n := range []int{16, 32, 48, 64, 128, 256, 512, 1024} {
		img := render(n)
		writePNG(filepath.Join(dir, fmt.Sprintf("rigo-%d.png", n)), img)
		if n == 256 && *pngDir == "" {
			writePNG(filepath.Join("Rigo.AppDir", "rigo.png"), img)
			writePNG(filepath.Join("Rigo.AppDir", ".DirIcon"), img)
			writePNG(filepath.Join(dir, "rigo.png"), img)
		}
	}
}

func writePNG(path string, img *image.RGBA) {
	f, err := os.Create(path)
	must(err)
	must(png.Encode(f, img))
	must(f.Close())
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "icon:", err)
		os.Exit(1)
	}
}
