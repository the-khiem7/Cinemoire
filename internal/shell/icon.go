package shell

import (
	"math"
	"sync"

	"cinemoire/internal/brand"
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

// TrayIcon draws the tray icon as a PNG: the mark of the app (a ring and a dot
// on a tile, see package brand). Idle shows the mark alone. Attention adds a
// bright red dot at the lower right, cut out of the tile so it stands apart
// from the deep-red ring. While uploading the ring dims and a bright arc
// travels around it (frame 0..Frames-1). dark is for a dark taskbar. Pictures
// are drawn once and kept.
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
	b := brand.PNG(iconSize, options(k))
	iconCache[k] = b
	return b
}

// AppIcon is the mark at 256 pixels as a PNG, for the window icon when the
// executable carries no icon resource.
func AppIcon() []byte { return brand.PNG(256, brand.Options{}) }

func options(k iconKey) brand.Options {
	o := brand.Options{NoOutline: k.dark}
	switch k.kind {
	case IconAttention:
		o.Badge = true
	case IconUploading:
		o.RingAlpha = brand.Dim
		o.Arc = true
		o.Head = 2 * math.Pi * float64(k.frame) / Frames
	}
	return o
}
