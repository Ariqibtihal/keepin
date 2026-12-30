// Package xz reads .xz files, the only form FFmpeg's builds for Linux come
// in and one Go's standard library does not read. It takes what such an
// archive is: one stream of blocks compressed with LZMA2, checked by CRC32,
// CRC64 or SHA-256 (https://tukaani.org/xz/xz-file-format.txt). Anything
// else is refused rather than guessed. It is part of the shared core.
package xz

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"hash/crc32"
	"hash/crc64"
	"io"
)

// ErrFormat marks a file that is damaged or not a .xz file.
var ErrFormat = errors.New("xz: the file is damaged")

// ErrUnsupported marks a .xz file made in a way this reader does not know.
var ErrUnsupported = errors.New("xz: not a form of .xz that is read here")

// MaxDict is the largest dictionary taken: that of FFmpeg's builds. A new one
// is asked of the system at its full size, but takes memory only as far as the
// content reaches.
const MaxDict = 256 << 20

var (
	magic  = []byte{0xFD, '7', 'z', 'X', 'Z', 0}
	footer = []byte{'Y', 'Z'}
)

// record is one block as the index lists it.
type record struct{ unpadded, size uint64 }

// Reader reads the content of one .xz file. The checks of the file are made
// as it is read: only io.EOF says that all of it is sound.
type Reader struct {
	in    *counter
	flags byte // the stream's check
	lz    lzma2
	block bool // one is under way
	check hash.Hash
	// start is where the block began, head its header's size.
	start, head uint64
	// size and packed are what the block's header says, -1 for nothing.
	size, packed int64
	wrote        uint64
	blocks       []record
	err          error
}

// counter counts the bytes taken from the file.
type counter struct {
	*bufio.Reader
	n uint64
}

func (c *counter) full(b []byte) error {
	n, err := io.ReadFull(c.Reader, b)
	c.n += uint64(n)
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

func (c *counter) one() (byte, error) {
	b, err := c.ReadByte()
	if err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return 0, err
	}
	c.n++
	return b, nil
}

// NewReader reads the file's header from r.
func NewReader(r io.Reader) (*Reader, error) {
	x := &Reader{in: &counter{Reader: bufio.NewReaderSize(r, 64<<10)}}
	var h [12]byte
	if err := x.in.full(h[:]); err != nil {
		return nil, err
	}
	if !bytes.Equal(h[:6], magic) || crc32.ChecksumIEEE(h[6:8]) != binary.LittleEndian.Uint32(h[8:]) {
		return nil, ErrFormat
	}
	if x.flags = h[7]; h[6] != 0 || newCheck(x.flags) == nil {
		return nil, fmt.Errorf("%w: check %#x", ErrUnsupported, h[6:8])
	}
	return x, nil
}

// none is the check of a file that has none.
type none struct{}

func (none) Write(p []byte) (int, error) { return len(p), nil }
func (none) Sum(b []byte) []byte         { return b }
func (none) Reset()                      {}
func (none) Size() int                   { return 0 }
func (none) BlockSize() int              { return 1 }

// newCheck is the check a stream's flags name, nil for one not known.
func newCheck(flags byte) hash.Hash {
	switch flags {
	case 0:
		return none{}
	case 1:
		return crc32.NewIEEE()
	case 4:
		return crc64.New(crc64.MakeTable(crc64.ECMA))
	case 10:
		return sha256.New()
	}
	return nil
}

// Read implements io.Reader.
func (x *Reader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for len(x.lz.ready) == 0 {
		if x.err != nil {
			return 0, x.err
		}
		x.err = x.next()
	}
	n := copy(p, x.lz.ready)
	x.lz.ready = x.lz.ready[n:]
	return n, nil
}

// next decodes the next chunk, going over from one block to the next, and
// returns io.EOF at the end of a sound file.
func (x *Reader) next() error {
	if !x.block {
		size, err := x.in.one()
		if err != nil {
			return err
		}
		if size == 0 {
			if err := x.index(); err != nil {
				return err
			}
			return io.EOF
		}
		return x.openBlock(size)
	}
	more, err := x.lz.chunk(x.in)
	if err != nil {
		return err
	}
	x.check.Write(x.lz.ready)
	x.wrote += uint64(len(x.lz.ready))
	if more {
		return nil
	}
	return x.closeBlock()
}

func (x *Reader) openBlock(size byte) error {
	x.start = x.in.n - 1
	h := make([]byte, (int(size)+1)*4)
	h[0] = size
	if err := x.in.full(h[1:]); err != nil {
		return err
	}
	end := len(h) - 4
	if crc32.ChecksumIEEE(h[:end]) != binary.LittleEndian.Uint32(h[end:]) {
		return ErrFormat
	}
	flags, rest := h[1], h[2:end]
	if flags&0x3F != 0 { // more filters than LZMA2, or bits reserved
		return fmt.Errorf("%w: filters", ErrUnsupported)
	}
	x.packed, x.size = -1, -1
	for i, to := range []*int64{&x.packed, &x.size} {
		if flags&(0x40<<i) == 0 {
			continue
		}
		v, n := vli(rest)
		if n == 0 {
			return ErrFormat
		}
		*to, rest = int64(v), rest[n:]
	}
	const lzma2ID = 0x21
	if len(rest) < 3 || rest[0] != lzma2ID || rest[1] != 1 {
		return fmt.Errorf("%w: filters", ErrUnsupported)
	}
	dict := rest[2]
	if len(bytes.Trim(rest[3:], "\x00")) != 0 || dict > 40 {
		return ErrFormat
	}
	bytes := uint64(2|dict&1) << (dict/2 + 11)
	if bytes > MaxDict {
		return fmt.Errorf("%w: a dictionary of %d MiB", ErrUnsupported, bytes>>20)
	}
	x.lz.reset(int(bytes))
	x.head = uint64(len(h))
	x.block, x.check, x.wrote = true, newCheck(x.flags), 0
	return nil
}

func (x *Reader) closeBlock() error {
	x.block = false
	packed := x.in.n - x.start - x.head
	if x.packed >= 0 && uint64(x.packed) != packed || x.size >= 0 && uint64(x.size) != x.wrote {
		return ErrFormat
	}
	if err := x.pad(packed); err != nil {
		return err
	}
	want := make([]byte, x.check.Size())
	if err := x.in.full(want); err != nil {
		return err
	}
	got := x.check.Sum(nil)
	if x.flags != 10 { // the CRCs are kept little-endian, and Go sums big-endian
		for i, j := 0, len(got)-1; i < j; i, j = i+1, j-1 {
			got[i], got[j] = got[j], got[i]
		}
	}
	if !bytes.Equal(got, want) {
		return ErrFormat
	}
	x.blocks = append(x.blocks, record{x.head + packed + uint64(len(want)), x.wrote})
	return nil
}

// pad takes the zeros that bring n to a multiple of four.
func (x *Reader) pad(n uint64) error {
	for ; n%4 != 0; n++ {
		if b, err := x.in.one(); err != nil {
			return err
		} else if b != 0 {
			return ErrFormat
		}
	}
	return nil
}

// index checks the list of blocks at the end of the file, and the footer,
// after which nothing more may come.
func (x *Reader) index() error {
	start := x.in.n - 1
	sum := crc32.NewIEEE()
	sum.Write([]byte{0})
	number := func() (uint64, error) {
		var v uint64
		for shift := 0; shift < 63; shift += 7 {
			b, err := x.in.one()
			if err != nil {
				return 0, err
			}
			sum.Write([]byte{b})
			v |= uint64(b&0x7F) << shift
			if b&0x80 == 0 {
				if b == 0 && shift > 0 {
					break
				}
				return v, nil
			}
		}
		return 0, ErrFormat
	}
	n, err := number()
	if err != nil {
		return err
	}
	if n != uint64(len(x.blocks)) {
		return ErrFormat
	}
	for _, b := range x.blocks {
		unpadded, err := number()
		if err != nil {
			return err
		}
		size, err := number()
		if err != nil {
			return err
		}
		if b != (record{unpadded, size}) {
			return ErrFormat
		}
	}
	for (x.in.n-start)%4 != 0 {
		b, err := x.in.one()
		if err != nil {
			return err
		}
		if b != 0 {
			return ErrFormat
		}
		sum.Write([]byte{0})
	}
	var end [16]byte // the index's CRC32, then the footer
	if err := x.in.full(end[:]); err != nil {
		return err
	}
	le := binary.LittleEndian
	length := x.in.n - start - 12
	if le.Uint32(end[:]) != sum.Sum32() || le.Uint32(end[4:]) != crc32.ChecksumIEEE(end[8:14]) ||
		(uint64(le.Uint32(end[8:]))+1)*4 != length || end[12] != 0 || end[13] != x.flags || !bytes.Equal(end[14:], footer) {
		return ErrFormat
	}
	if _, err := x.in.ReadByte(); err != io.EOF {
		if err == nil {
			err = fmt.Errorf("%w: more than one stream", ErrUnsupported)
		}
		return err
	}
	return nil
}

// vli reads a number of the format from b and how many bytes it took, 0 when
// it is malformed.
func vli(b []byte) (uint64, int) {
	var v uint64
	for i := 0; i < len(b) && i < 9; i++ {
		v |= uint64(b[i]&0x7F) << (7 * i)
		if b[i]&0x80 == 0 {
			if b[i] == 0 && i > 0 {
				return 0, 0
			}
			return v, i + 1
		}
	}
	return 0, 0
}
