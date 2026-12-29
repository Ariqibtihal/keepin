// Package piccheck tells what a picture file is by its content and whether it
// is whole, without decoding it: its header names the type and the size, and
// its own structure its end. A file's name or a server's word says little: a
// site serves a WebP as image/jpeg, or a page of an error in its place.
package piccheck

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ErrInvalid marks a file that is no whole picture of a known type.
var ErrInvalid = errors.New("piccheck: invalid")

// Info is what a picture's header says.
type Info struct {
	// Ext is the extension of the picture's type, with its dot.
	Ext           string
	Width, Height int
}

// Types are the extensions File tells, and the media type of each.
var Types = map[string]string{
	".jpg": "image/jpeg", ".png": "image/png", ".webp": "image/webp",
	".heic": "image/heic", ".avif": "image/avif", ".gif": "image/gif",
}

// Named reports a file name of one of these types.
func Named(name string) bool { return Types[strings.ToLower(filepath.Ext(name))] != "" }

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// File reads the picture at path.
func File(path string) (Info, error) {
	f, err := os.Open(path)
	if err != nil {
		return Info{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return Info{}, err
	}
	return Read(f, st.Size())
}

// Read reads a picture of size bytes from r.
func Read(r io.ReaderAt, size int64) (Info, error) {
	head := make([]byte, 16)
	if n, err := r.ReadAt(head, 0); n < len(head) {
		if err != nil && err != io.EOF {
			return Info{}, err
		}
		return Info{}, invalid("%d bytes", size)
	}
	var info Info
	var err error
	switch {
	case bytes.HasPrefix(head, []byte{0xFF, 0xD8, 0xFF}):
		info, err = jpeg(r, size)
	case bytes.HasPrefix(head, []byte("\x89PNG\r\n\x1a\n")):
		info, err = png(r, size)
	case string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP":
		info, err = webp(r, size, int64(binary.LittleEndian.Uint32(head[4:])))
	case string(head[4:8]) == "ftyp":
		info, err = heif(r, size)
	case string(head[:4]) == "GIF8":
		info, err = gif(r, size)
	default:
		return Info{}, invalid("no known type")
	}
	if err != nil {
		return Info{}, err
	}
	if info.Width <= 0 || info.Height <= 0 {
		return Info{}, invalid("a size of %d x %d", info.Width, info.Height)
	}
	return info, nil
}

// at reads n bytes, all of them inside the file.
func at(r io.ReaderAt, size, off int64, n int) ([]byte, error) {
	if off < 0 || off+int64(n) > size {
		return nil, invalid("cut short at %d", size)
	}
	b := make([]byte, n)
	if k, err := r.ReadAt(b, off); k < n {
		if err == io.EOF || err == nil {
			return nil, invalid("cut short at %d", off+int64(k))
		}
		return nil, err
	}
	return b, nil
}

// jpeg walks the segments to the picture's own, and looks for the end mark
// after it. Phones and sites put more data behind that.
func jpeg(r io.ReaderAt, size int64) (Info, error) {
	info := Info{Ext: ".jpg"}
	off := int64(2)
	for {
		b, err := at(r, size, off, 4)
		if err != nil {
			return info, err
		}
		if b[0] != 0xFF {
			return info, invalid("no segment at %d", off)
		}
		switch m := b[1]; {
		case m == 0xFF: // fill
			off++
			continue
		case m == 0x01 || m >= 0xD0 && m <= 0xD7: // no length
			off += 2
			continue
		case m == 0xD9:
			return info, invalid("no picture")
		case m >= 0xC0 && m <= 0xCF && m != 0xC4 && m != 0xC8 && m != 0xCC:
			s, err := at(r, size, off+5, 4)
			if err != nil {
				return info, err
			}
			info.Height, info.Width = int(binary.BigEndian.Uint16(s)), int(binary.BigEndian.Uint16(s[2:]))
		case m == 0xDA:
			if !endMark(r, off+2, size) {
				return info, invalid("a JPEG without its end")
			}
			return info, nil
		}
		off += 2 + int64(binary.BigEndian.Uint16(b[2:]))
	}
}

// endMark reports a JPEG's end mark between from and to, found from the back:
// it is the file's last bytes as a rule.
func endMark(r io.ReaderAt, from, to int64) bool {
	const step = 64 << 10
	buf := make([]byte, step+1)
	for to > from {
		start := max(from, to-step)
		b := buf[:to-start]
		if n, _ := r.ReadAt(b, start); n < len(b) {
			return false
		}
		if bytes.Contains(b, []byte{0xFF, 0xD9}) {
			return true
		}
		if start == from {
			return false
		}
		to = start + 1 // the mark may lie across two steps
	}
	return false
}

func png(r io.ReaderAt, size int64) (Info, error) {
	info := Info{Ext: ".png"}
	b, err := at(r, size, 8, 16)
	if err != nil {
		return info, err
	}
	if string(b[4:8]) != "IHDR" {
		return info, invalid("a PNG without its header")
	}
	info.Width, info.Height = int(binary.BigEndian.Uint32(b[8:])), int(binary.BigEndian.Uint32(b[12:]))
	for off := int64(8); ; {
		c, err := at(r, size, off, 8)
		if err != nil {
			return info, err
		}
		off += 12 + int64(binary.BigEndian.Uint32(c))
		if string(c[4:]) == "IEND" {
			if off > size {
				return info, invalid("cut short at %d", size)
			}
			return info, nil
		}
	}
}

func webp(r io.ReaderAt, size, riff int64) (Info, error) {
	info := Info{Ext: ".webp"}
	if riff+8 > size {
		return info, invalid("a WebP of %d bytes, %d told", size, riff+8)
	}
	b, err := at(r, size, 12, 18)
	if err != nil {
		return info, err
	}
	switch data := b[8:]; string(b[:4]) {
	case "VP8 ":
		if data[3] != 0x9D || data[4] != 0x01 || data[5] != 0x2A {
			return info, invalid("a WebP without its picture")
		}
		info.Width, info.Height = int(binary.LittleEndian.Uint16(data[6:])&0x3FFF), int(binary.LittleEndian.Uint16(data[8:])&0x3FFF)
	case "VP8L":
		if data[0] != 0x2F {
			return info, invalid("a WebP without its picture")
		}
		v := binary.LittleEndian.Uint32(data[1:])
		info.Width, info.Height = int(v&0x3FFF)+1, int(v>>14&0x3FFF)+1
	case "VP8X":
		three := func(p []byte) int { return int(p[0]) | int(p[1])<<8 | int(p[2])<<16 }
		info.Width, info.Height = three(data[4:])+1, three(data[7:])+1
	default:
		return info, invalid("a WebP of an unknown kind")
	}
	return info, nil
}

func gif(r io.ReaderAt, size int64) (Info, error) {
	info := Info{Ext: ".gif"}
	b, err := at(r, size, 6, 4)
	if err != nil {
		return info, err
	}
	info.Width, info.Height = int(binary.LittleEndian.Uint16(b)), int(binary.LittleEndian.Uint16(b[2:]))
	last, err := at(r, size, size-1, 1)
	if err != nil {
		return info, err
	}
	if last[0] != 0x3B {
		return info, invalid("a GIF without its end")
	}
	return info, nil
}

// maxMeta bounds the description of a HEIC, which holds no picture data.
const maxMeta = 4 << 20

// heif reads a HEIC or an AVIF: boxes that reach to the file's end, the size
// among the picture's properties.
func heif(r io.ReaderAt, size int64) (Info, error) {
	var info Info
	for off := int64(0); off < size; {
		b, err := at(r, size, off, 8)
		if err != nil {
			return info, err
		}
		n, head := int64(binary.BigEndian.Uint32(b)), int64(8)
		switch n {
		case 0:
			n = size - off
		case 1:
			l, err := at(r, size, off+8, 8)
			if err != nil {
				return info, err
			}
			n, head = int64(binary.BigEndian.Uint64(l)), 16
		}
		if n < head || n > size-off {
			return info, invalid("a box of %d bytes at %d of %d", n, off, size)
		}
		switch typ := string(b[4:]); typ {
		case "ftyp", "meta":
			if n > maxMeta {
				return info, invalid("a description of %d bytes", n)
			}
			body, err := at(r, size, off+head, int(n-head))
			if err != nil {
				return info, err
			}
			if typ == "ftyp" {
				info.Ext = brand(body)
			} else if len(body) > 4 {
				info.Width, info.Height = largest(body[4:])
			}
		}
		off += n
	}
	if info.Ext == "" {
		return info, invalid("not a picture")
	}
	return info, nil
}

// brand is the extension of a file type box's brands, "" for a video.
func brand(ftyp []byte) string {
	for i := 0; i+4 <= len(ftyp); i += 4 {
		if i == 4 {
			continue // the version
		}
		switch string(ftyp[i : i+4]) {
		case "avif", "avis":
			return ".avif"
		case "heic", "heix", "heim", "heis", "hevc", "hevx":
			return ".heic"
		}
	}
	return ""
}

// largest is the size of the largest picture described in boxes: a HEIC is
// made of tiles, and has a small one beside it.
func largest(boxes []byte) (w, h int) {
	for len(boxes) >= 8 {
		n := int(binary.BigEndian.Uint32(boxes))
		if n < 8 || n > len(boxes) {
			return w, h
		}
		body := boxes[8:n]
		var bw, bh int
		switch string(boxes[4:8]) {
		case "iprp", "ipco":
			bw, bh = largest(body)
		case "ispe":
			if len(body) >= 12 {
				bw, bh = int(binary.BigEndian.Uint32(body[4:])), int(binary.BigEndian.Uint32(body[8:]))
			}
		}
		if bw*bh > w*h {
			w, h = bw, bh
		}
		boxes = boxes[n:]
	}
	return w, h
}
