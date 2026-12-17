// Package brand draws the Cinémoire mark: a deep-red ring and dot on a warm
// off-white rounded tile. The geometry is the one of the approved icon (a 64 by
// 64 box, tile x2 y2 60x60 corner radius 16, ring radius 17 and width 5, dot
// radius 8). Pictures are rasterised here with supersampling, so no image
// file and no drawing library is needed.
package brand

import (
	"image"
	"image/color"
	"math"
)

// Box is the side of the design box the geometry is written in.
const Box = 64

// Colours of the mark.
var (
	Tile        = color.NRGBA{R: 0xf6, G: 0xf5, B: 0xf2, A: 0xff}
	TileOutline = color.NRGBA{R: 0xd9, G: 0xd7, B: 0xd1, A: 0xff}
	Red         = color.NRGBA{R: 0x8a, G: 0x1f, B: 0x2d, A: 0xff}
	// Alert is the brighter red of the attention badge, so it does not
	// disappear against the deep-red ring.
	Alert = color.NRGBA{R: 0xe0, G: 0x3a, B: 0x4b, A: 0xff}
)

// Geometry, in design box units.
const (
	tileLo, tileHi = 2.0, 62.0
	tileRadius     = 16.0
	outlineWidth   = 1.5
	ringRadius     = 17.0
	ringWidth      = 5.0
	dotRadius      = 8.0
	centre         = 32.0

	badgeX, badgeY = 48.0, 48.0
	badgeRadius    = 11.0
	badgeHalo      = 15.0
)

// Options select a variant of the mark. The zero value is the plain mark of
// the approved icon.
type Options struct {
	// NoOutline leaves out the thin tile outline (for a dark taskbar).
	NoOutline bool
	// RingAlpha is the strength of the ring, 0 meaning the default 1. Use
	// Dim for a faint ring.
	RingAlpha float64
	// Arc draws a bright arc over the ring whose head sits at angle Head
	// (radians, clockwise from the right) and whose tail fades behind it.
	Arc  bool
	Head float64
	// Badge draws the attention dot at the lower right, with a transparent
	// halo cut out around it.
	Badge bool
}

// Dim is a RingAlpha for a faint ring behind a travelling arc.
const Dim = 0.3

// Render draws the mark at size by size pixels.
func Render(size int, o Options) *image.NRGBA {
	const ss = 8 // samples per pixel side
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	scale := float64(Box) / float64(size)
	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			var r, g, b, a float64 // premultiplied sums
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					x := (float64(px) + (float64(sx)+0.5)/ss) * scale
					y := (float64(py) + (float64(sy)+0.5)/ss) * scale
					c := sample(x, y, o)
					r += float64(c.R) * c.A
					g += float64(c.G) * c.A
					b += float64(c.B) * c.A
					a += c.A
				}
			}
			if a == 0 {
				continue
			}
			img.SetNRGBA(px, py, color.NRGBA{
				R: uint8(math.Round(r / a)),
				G: uint8(math.Round(g / a)),
				B: uint8(math.Round(b / a)),
				A: uint8(math.Round(a / (ss * ss) * 255)),
			})
		}
	}
	return img
}

type rgba struct {
	R, G, B, A float64 // A is 0..1; R, G, B are 0..255, not premultiplied
}

func over(top, bottom rgba) rgba {
	a := top.A + bottom.A*(1-top.A)
	if a == 0 {
		return rgba{}
	}
	f := func(t, b float64) float64 { return (t*top.A + b*bottom.A*(1-top.A)) / a }
	return rgba{f(top.R, bottom.R), f(top.G, bottom.G), f(top.B, bottom.B), a}
}

func fromNRGBA(c color.NRGBA, alpha float64) rgba {
	return rgba{float64(c.R), float64(c.G), float64(c.B), alpha}
}

// sample returns the colour of one point of the design box.
func sample(x, y float64, o Options) rgba {
	// Rounded square: signed distance, negative inside.
	half := (tileHi - tileLo) / 2
	qx := math.Abs(x-centre) - (half - tileRadius)
	qy := math.Abs(y-centre) - (half - tileRadius)
	sd := math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - tileRadius

	var out rgba
	if sd <= outlineWidth/2 {
		out = fromNRGBA(Tile, 1)
		if !o.NoOutline && sd >= -outlineWidth/2 {
			out = fromNRGBA(TileOutline, 1)
		}
	} else {
		return rgba{}
	}

	d := math.Hypot(x-centre, y-centre)
	ringA := 1.0
	if o.RingAlpha > 0 {
		ringA = o.RingAlpha
	}
	if math.Abs(d-ringRadius) <= ringWidth/2 {
		out = over(fromNRGBA(Red, ringA), out)
		if o.Arc {
			theta := math.Atan2(y-centre, x-centre)
			diff := math.Mod(o.Head-theta+4*math.Pi, 2*math.Pi)
			arc := math.Max(0, 1-diff/(math.Pi*0.9))
			out = over(fromNRGBA(Red, arc), out)
		}
	}
	if d <= dotRadius {
		out = over(fromNRGBA(Red, 1), out)
	}
	if o.Badge {
		bd := math.Hypot(x-badgeX, y-badgeY)
		if bd <= badgeRadius {
			return fromNRGBA(Alert, 1)
		}
		if bd <= badgeHalo {
			return rgba{}
		}
	}
	return out
}
