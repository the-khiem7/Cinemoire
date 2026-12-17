package shell

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"sync"
)

// Frames is the number of pictures of the uploading ring.
const Frames = 12

const iconSize = 64

type iconKey struct {
	kind  IconKind
	frame int
	dark  bool
}

var (
	iconMu    sync.Mutex
	iconCache = map[iconKey][]byte{}
)

// TrayIcon draws the tray icon as a PNG: a thin ring around a dot, the mark of
// the app. A red dot at the lower right means attention, and while uploading a
// bright arc travels around the ring (frame 0..Frames-1). dark is for a dark
// taskbar. Pictures are drawn once and kept.
func TrayIcon(kind IconKind, frame int, dark bool) []byte {
	if kind != IconUploading {
		frame = 0
	}
	frame = ((frame % Frames) + Frames) % Frames
	k := iconKey{kind, frame, dark}
	iconMu.Lock()
	defer iconMu.Unlock()
	if b, ok := iconCache[k]; ok {
		return b
	}
	b := drawIcon(k)
	iconCache[k] = b
	return b
}

func drawIcon(k iconKey) []byte {
	ink := color.NRGBA{R: 28, G: 28, B: 30}
	red := color.NRGBA{R: 138, G: 31, B: 45}
	if k.dark {
		ink = color.NRGBA{R: 242, G: 240, B: 234}
		red = color.NRGBA{R: 224, G: 74, B: 88}
	}
	const (
		c      = float64(iconSize-1) / 2
		ringLo = 20.0
		ringHi = 26.5
		dotR   = 8.0
		badgeX = 48.0
		badgeY = 48.0
		badgeR = 11.0
		gapR   = 15.0 // transparent halo around the badge
	)
	head := 2 * math.Pi * float64(k.frame) / Frames
	img := image.NewNRGBA(image.Rect(0, 0, iconSize, iconSize))
	for y := 0; y < iconSize; y++ {
		for x := 0; x < iconSize; x++ {
			fx, fy := float64(x), float64(y)
			d := math.Hypot(fx-c, fy-c)
			ring := cover(d, ringLo, ringHi)
			dot := cover(d, 0, dotR)
			var out color.NRGBA
			var a float64
			switch k.kind {
			case IconUploading:
				// Dim ring, with a bright arc whose tail fades behind its head.
				theta := math.Atan2(fy-c, fx-c)
				diff := math.Mod(head-theta+4*math.Pi, 2*math.Pi)
				arc := math.Max(0, 1-diff/(math.Pi*0.9))
				ringA := ring * (0.28 + 0.72*arc)
				a = math.Max(ringA, dot)
				out = ink
				if ringA > dot {
					out = mix(ink, red, arc)
				}
			default:
				a = math.Max(ring, dot)
				out = ink
			}
			if k.kind == IconAttention {
				bd := math.Hypot(fx-badgeX, fy-badgeY)
				a *= 1 - cover(bd, 0, gapR)
				if b := cover(bd, 0, badgeR); b > 0 {
					// Red dot over whatever is left of the mark.
					na := b + a*(1-b)
					out = mix(out, red, b/na)
					a = na
				}
			}
			if a > 0 {
				out.A = uint8(math.Round(math.Min(1, a) * 255))
				img.SetNRGBA(x, y, out)
			}
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

// cover is 1 where distance d lies in [lo, hi], with a soft one pixel edge.
func cover(d, lo, hi float64) float64 {
	if lo <= 0 { // a disc has no inner edge
		return math.Max(0, math.Min(1, hi-d+0.5))
	}
	return math.Max(0, math.Min(1, math.Min(d-lo+0.5, hi-d+0.5)))
}

// mix blends from a to b by t (0..1).
func mix(a, b color.NRGBA, t float64) color.NRGBA {
	t = math.Max(0, math.Min(1, t))
	f := func(x, y uint8) uint8 { return uint8(math.Round(float64(x)*(1-t) + float64(y)*t)) }
	return color.NRGBA{R: f(a.R, b.R), G: f(a.G, b.G), B: f(a.B, b.B)}
}
