package brand

import (
	"bytes"
	"encoding/binary"
	"image/png"
)

// IconSizes are the sizes of the app icon, from the tray to Explorer.
var IconSizes = []int{16, 20, 24, 32, 40, 48, 64, 256}

// PNG draws the mark at size by size pixels as a PNG.
func PNG(size int, o Options) []byte {
	var buf bytes.Buffer
	_ = png.Encode(&buf, Render(size, o))
	return buf.Bytes()
}

// ICO builds a multi-size .ico file with one PNG picture per size. Sizes must
// be 1..256.
func ICO(sizes []int) []byte {
	pics := make([][]byte, len(sizes))
	for i, s := range sizes {
		pics[i] = PNG(s, Options{})
	}
	var out bytes.Buffer
	w := func(v any) { _ = binary.Write(&out, binary.LittleEndian, v) }
	w(uint16(0))
	w(uint16(1)) // type: icon
	w(uint16(len(sizes)))
	offset := 6 + 16*len(sizes)
	for i, s := range sizes {
		dim := uint8(s)
		if s >= 256 {
			dim = 0 // 0 means 256
		}
		out.WriteByte(dim)
		out.WriteByte(dim)
		out.WriteByte(0) // no palette
		out.WriteByte(0)
		w(uint16(1))  // planes
		w(uint16(32)) // bits per pixel
		w(uint32(len(pics[i])))
		w(uint32(offset))
		offset += len(pics[i])
	}
	for _, p := range pics {
		out.Write(p)
	}
	return out.Bytes()
}
