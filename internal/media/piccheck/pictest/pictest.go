// Package pictest makes small whole pictures for tests, one of each type
// Keepin saves.
package pictest

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
)

func plain(w, h int) image.Image {
	m := image.NewPaletted(image.Rect(0, 0, w, h), color.Palette{color.Black, color.White})
	for i := range m.Pix {
		m.Pix[i] = uint8(i / 3 % 2)
	}
	return m
}

// JPEG, PNG and GIF are real ones.
func JPEG(w, h int) []byte {
	var b bytes.Buffer
	_ = jpeg.Encode(&b, plain(w, h), nil)
	return b.Bytes()
}

func PNG(w, h int) []byte {
	var b bytes.Buffer
	_ = png.Encode(&b, plain(w, h))
	return b.Bytes()
}

func GIF(w, h int) []byte {
	var b bytes.Buffer
	_ = gif.Encode(&b, plain(w, h), nil)
	return b.Bytes()
}

// WebP has the header of one and no picture data that decodes.
func WebP(w, h int) []byte {
	data := make([]byte, 10, 64)
	data[4], data[5], data[6] = byte(w-1), byte((w-1)>>8), byte((w-1)>>16)
	data[7], data[8], data[9] = byte(h-1), byte((h-1)>>8), byte((h-1)>>16)
	body := append([]byte("WEBP"), chunk("VP8X", data)...)
	body = append(body, chunk("VP8L", append([]byte{0x2F}, make([]byte, 31)...))...)
	return append(binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(len(body))), body...)
}

func chunk(name string, data []byte) []byte {
	return append(binary.LittleEndian.AppendUint32([]byte(name), uint32(len(data))), data...)
}

// HEIC describes a tile and the whole picture, and holds no data that decodes.
func HEIC(w, h int) []byte {
	ispe := func(w, h int) []byte {
		b := binary.BigEndian.AppendUint32(make([]byte, 4), uint32(w))
		return box("ispe", binary.BigEndian.AppendUint32(b, uint32(h)))
	}
	ipco := box("ipco", append(ispe(8, 8), ispe(w, h)...))
	meta := box("meta", append(make([]byte, 4), box("iprp", ipco)...))
	out := box("ftyp", []byte("mif1\x00\x00\x00\x00mif1heic"))
	return append(append(out, meta...), box("mdat", make([]byte, 64))...)
}

func box(name string, data []byte) []byte {
	return append(append(binary.BigEndian.AppendUint32(nil, uint32(len(data)+8)), name...), data...)
}
