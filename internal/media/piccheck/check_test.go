package piccheck_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"

	"keepin.my.id/desktop/internal/media/piccheck"
	"keepin.my.id/desktop/internal/media/piccheck/pictest"
)

func read(b []byte) (piccheck.Info, error) { return piccheck.Read(bytes.NewReader(b), int64(len(b))) }

var makers = map[string]func(w, h int) []byte{
	".jpg": pictest.JPEG, ".png": pictest.PNG, ".gif": pictest.GIF, ".webp": pictest.WebP, ".heic": pictest.HEIC,
}

func TestTypesAndSizes(t *testing.T) {
	for ext, make := range makers {
		whole := make(321, 45)
		if got, err := read(whole); err != nil || got != (piccheck.Info{Ext: ext, Width: 321, Height: 45}) {
			t.Errorf("%s: %+v, %v", ext, got, err)
		}
		if piccheck.Types[ext] == "" {
			t.Errorf("%s has no media type", ext)
		}
		// Cut anywhere, it is not the whole picture.
		for _, n := range []int{len(whole) - 1, len(whole) - 12, len(whole) / 2, 20, 3, 0} {
			if got, err := read(whole[:n]); !errors.Is(err, piccheck.ErrInvalid) {
				t.Errorf("%s cut to %d of %d: %+v, %v", ext, n, len(whole), got, err)
			}
		}
	}
}

func TestOtherWebPs(t *testing.T) {
	riff := func(name string, data []byte) []byte {
		body := append([]byte("WEBP"+name), binary.LittleEndian.AppendUint32(nil, uint32(len(data)))...)
		body = append(body, data...)
		return append(binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(len(body))), body...)
	}
	lossy := append([]byte{0, 0, 0, 0x9D, 0x01, 0x2A, 0x38, 0x04, 0xA0, 0x05}, make([]byte, 20)...) // 1080 x 1440
	lossless := append(binary.LittleEndian.AppendUint32([]byte{0x2F}, 1079|1439<<14), make([]byte, 20)...)
	for name, b := range map[string][]byte{"lossy": riff("VP8 ", lossy), "lossless": riff("VP8L", lossless)} {
		if got, err := read(b); err != nil || got.Width != 1080 || got.Height != 1440 {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
}

// A phone's live photo carries its clip behind the JPEG.
func TestDataBehindAJPEG(t *testing.T) {
	b := append(pictest.JPEG(64, 48), make([]byte, 200<<10)...)
	if got, err := read(b); err != nil || got.Width != 64 {
		t.Errorf("%+v, %v", got, err)
	}
}

func TestNotAPicture(t *testing.T) {
	video := append([]byte("\x00\x00\x00\x14ftypisom\x00\x00\x00\x00mp42"), "\x00\x00\x00\x08mdat"...)
	for name, b := range map[string][]byte{
		"a page":        []byte("<html><title>403 Forbidden</title></html>"),
		"a video":       video,
		"no size":       append([]byte("GIF89a\x00\x00\x00\x00"), 0, 0, 0, 0, 0, 0, 0x3B),
		"a JPEG's head": {0xFF, 0xD8, 0xFF, 0xE0, 0, 4, 0, 0, 0xFF, 0xD9, 0, 0, 0, 0, 0, 0, 0},
	} {
		if got, err := read(b); !errors.Is(err, piccheck.ErrInvalid) {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
}
