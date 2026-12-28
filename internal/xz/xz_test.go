package xz

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/iotest"
)

func read(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func unpack(b []byte) ([]byte, error) {
	r, err := NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}

// Files that XZ Utils made (testdata/README.md): text, bytes that do not
// pack, runs, a dictionary smaller than the content, and each check.
func TestReadsWhatXzWrites(t *testing.T) {
	for name, want := range map[string]string{
		"text-crc64.xz":   "ebe8677a1bc5e8f9e0f6b969c2c59a665bad1c175bd67d2eec43a7361c2d8600",
		"mixed-sha256.xz": "1f5223f7672fbf0371f51cb4bcb759ec85eccd7a678f25b0ac26c6aaa6acaa69",
		"long.xz":         "60a76f70dafaaec9e56165929d519f55b9e8aed0f2805fda5574448c46ece8d6",
		"empty-crc32.xz":  "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
	} {
		b := read(t, name)
		got, err := unpack(b)
		if sum := sha256.Sum256(got); err != nil || hex.EncodeToString(sum[:]) != want {
			t.Errorf("%s: %d bytes, %x, %v", name, len(got), sum, err)
		}
		r, err := NewReader(iotest.OneByteReader(bytes.NewReader(b)))
		if err != nil {
			t.Fatal(err)
		}
		if slow, err := io.ReadAll(iotest.OneByteReader(r)); err != nil || !bytes.Equal(slow, got) {
			t.Errorf("%s: a byte at a time gives something else: %v", name, err)
		}
	}
}

// No changed or cut file reads to its end, and none panics.
func TestDamagedFiles(t *testing.T) {
	for _, name := range []string{"text-crc64.xz", "mixed-sha256.xz", "empty-crc32.xz"} {
		whole := read(t, name)
		step := 1 + len(whole)/500
		for i := 0; i < len(whole); i += step {
			b := bytes.Clone(whole)
			b[i] ^= 1 << (i % 8)
			if _, err := unpack(b); err == nil {
				t.Errorf("%s: byte %d changed, and read all the same", name, i)
			}
			if _, err := unpack(whole[:i]); !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Errorf("%s: cut at %d: %v", name, i, err)
			}
		}
		if _, err := unpack(append(bytes.Clone(whole), 0)); err == nil {
			t.Errorf("%s: a byte more, and read all the same", name)
		}
	}
	if _, err := unpack([]byte("PK\x03\x04 is not an xz file")); !errors.Is(err, ErrFormat) {
		t.Error(err)
	}
}

func TestUnknownFilter(t *testing.T) {
	if _, err := unpack(read(t, "x86-filter.xz")); !errors.Is(err, ErrUnsupported) {
		t.Errorf("a filter not known: %v", err)
	}
}

// The dictionary asked for is bounded before it is taken from memory.
func TestDictionaryBound(t *testing.T) {
	r, err := NewReader(bytes.NewReader(read(t, "text-crc64.xz")))
	if err != nil {
		t.Fatal(err)
	}
	r.lz.window = nil
	h := []byte{2, 0, 0x21, 1, 40, 0, 0, 0}
	r.in.n = 0
	r.in.Reader.Reset(bytes.NewReader(withCRC(h)))
	b, _ := r.in.one()
	if err := r.openBlock(b); !errors.Is(err, ErrUnsupported) || r.lz.window != nil {
		t.Errorf("4 GiB: %v, %d bytes taken", err, len(r.lz.window))
	}
}

func FuzzReader(f *testing.F) {
	for _, name := range []string{"text-crc64.xz", "mixed-sha256.xz", "empty-crc32.xz", "x86-filter.xz"} {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) { _, _ = unpack(b) })
}

func withCRC(h []byte) []byte {
	return binary.LittleEndian.AppendUint32(h, crc32.ChecksumIEEE(h))
}
