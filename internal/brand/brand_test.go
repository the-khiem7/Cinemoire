package brand

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestRenderPixels(t *testing.T) {
	for _, size := range IconSizes {
		img := Render(size, Options{})
		if img.Bounds().Dx() != size || img.Bounds().Dy() != size {
			t.Fatalf("size %d: got %v", size, img.Bounds())
		}
		mid := size / 2
		// The centre of the design is the dot: the brand red, opaque.
		if c := img.NRGBAAt(mid, mid); c != Red {
			t.Errorf("size %d centre = %+v, want the brand red %+v", size, c, Red)
		}
		// The corner lies outside the rounded tile: fully transparent.
		if c := img.NRGBAAt(0, 0); c.A != 0 {
			t.Errorf("size %d corner = %+v, want transparent", size, c)
		}
		if c := img.NRGBAAt(size-1, size-1); c.A != 0 {
			t.Errorf("size %d far corner = %+v, want transparent", size, c)
		}
	}
}

func TestRenderTileAndRing(t *testing.T) {
	img := Render(256, Options{})
	// 4 units = 16 px from the left on the middle row: inside the tile, off the ring.
	if c := img.NRGBAAt(16, 128); c != Tile {
		t.Errorf("tile = %+v, want %+v", c, Tile)
	}
	// Ring: radius 17 units = 68 px from the centre.
	if c := img.NRGBAAt(128+68, 128); c != Red {
		t.Errorf("ring = %+v, want %+v", c, Red)
	}
	// Between dot (8 units) and ring (14.5 units): tile again, at 11 units = 44 px.
	if c := img.NRGBAAt(128+44, 128); c != Tile {
		t.Errorf("gap = %+v, want %+v", c, Tile)
	}
}

func TestBadgeAndDim(t *testing.T) {
	img := Render(64, Options{Badge: true})
	if c := img.NRGBAAt(48, 48); c != Alert {
		t.Errorf("badge = %+v, want %+v", c, Alert)
	}
	if c := img.NRGBAAt(38, 38); c.A != 0 {
		t.Errorf("badge halo = %+v, want transparent", c)
	}
	dim := Render(64, Options{RingAlpha: Dim})
	full := Render(64, Options{})
	if dim.NRGBAAt(32+17, 32) == full.NRGBAAt(32+17, 32) {
		t.Error("dim ring equals the full ring")
	}
	if dim.NRGBAAt(32, 32) != full.NRGBAAt(32, 32) {
		t.Error("dim ring changes the dot")
	}
}

// parseICO reads the directory of an .ico file with PNG pictures.
func parseICO(t *testing.T, b []byte) (sizes []int, pics []image.Image) {
	t.Helper()
	if len(b) < 6 || binary.LittleEndian.Uint16(b[0:]) != 0 || binary.LittleEndian.Uint16(b[2:]) != 1 {
		t.Fatal("not an icon file")
	}
	n := int(binary.LittleEndian.Uint16(b[4:]))
	for i := 0; i < n; i++ {
		e := b[6+16*i:]
		w := int(e[0])
		if w == 0 {
			w = 256
		}
		length := int(binary.LittleEndian.Uint32(e[8:]))
		off := int(binary.LittleEndian.Uint32(e[12:]))
		img, err := png.Decode(bytes.NewReader(b[off : off+length]))
		if err != nil {
			t.Fatalf("picture %d: %v", i, err)
		}
		if img.Bounds().Dx() != w || img.Bounds().Dy() != w {
			t.Errorf("picture %d is %v, directory says %d", i, img.Bounds(), w)
		}
		sizes = append(sizes, w)
		pics = append(pics, img)
	}
	return sizes, pics
}

func TestICO(t *testing.T) {
	sizes, pics := parseICO(t, ICO(IconSizes))
	want := []int{16, 20, 24, 32, 40, 48, 64, 256}
	if len(sizes) != len(want) {
		t.Fatalf("sizes %v, want %v", sizes, want)
	}
	for i, s := range want {
		if sizes[i] != s {
			t.Fatalf("sizes %v, want %v", sizes, want)
		}
		mid := s / 2
		if c := color.NRGBAModel.Convert(pics[i].At(mid, mid)).(color.NRGBA); c != Red {
			t.Errorf("size %d centre = %+v, want red", s, c)
		}
		if _, _, _, a := pics[i].At(0, 0).RGBA(); a != 0 {
			t.Errorf("size %d corner is not transparent", s)
		}
	}
}

// The committed file must be what the generator makes now.
func TestCommittedICOIsCurrent(t *testing.T) {
	got, err := os.ReadFile(filepath.Join("..", "..", "cmd", "cinemoire", "build", "app.ico"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, ICO(IconSizes)) {
		t.Error("cmd/cinemoire/build/app.ico is out of date: run go run ./cmd/cinemoire/build/genicon")
	}
}
