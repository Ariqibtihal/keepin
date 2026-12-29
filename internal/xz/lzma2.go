package xz

import "encoding/binary"

// What one LZMA2 chunk may hold, packed and unpacked.
const (
	maxPacked   = 1 << 16
	maxUnpacked = 1 << 21
)

// slack is room after a chunk's bytes, more than one symbol can take: only
// after each symbol is it checked that the chunk held it all.
const slack = 64

// lzma2 decodes the chunks of a block.
type lzma2 struct {
	// window holds what matches reach back to, the last dict bytes at
	// least, and behind it what is decoded next: a match never goes around
	// an end.
	window     []byte
	dict, pos  int
	ready      []byte // decoded, not read yet
	started    bool   // the first chunk began a dictionary
	needsProps bool   // the next packed chunk must bring its properties
	lz         lzma
	packed     [maxPacked + slack]byte
}

// reset readies the decoder for a new block.
func (l *lzma2) reset(dict int) {
	dict = max(dict, 4096)
	if want := dict + max(maxUnpacked, dict/8) + 16; len(l.window) < want {
		l.window = make([]byte, want)
	}
	l.dict, l.pos, l.ready, l.started, l.needsProps = dict, 0, nil, false, true
}

// chunk decodes the next chunk to ready, whose bytes from the last one were
// all read; it returns false at the end of the block.
func (l *lzma2) chunk(in *counter) (more bool, err error) {
	l.ready = nil
	control, err := in.one()
	if err != nil {
		return false, err
	}
	switch {
	case control == 0:
		return false, nil
	case control == 1 || control >= 0xE0: // a new dictionary
		l.pos, l.started, l.needsProps = 0, true, true
	case !l.started || control > 2 && control < 0x80:
		return false, ErrFormat
	}
	if control < 0x80 { // bytes as they are
		var h [2]byte
		if err := in.full(h[:]); err != nil {
			return false, err
		}
		out := l.room(int(binary.BigEndian.Uint16(h[:])) + 1)
		if err := in.full(out); err != nil {
			return false, err
		}
		l.pos += len(out)
		l.ready = out
		return true, nil
	}
	var h [4]byte
	if err := in.full(h[:]); err != nil {
		return false, err
	}
	size := int(control&0x1F)<<16 + int(binary.BigEndian.Uint16(h[:])) + 1
	packed := int(binary.BigEndian.Uint16(h[2:])) + 1
	switch {
	case control >= 0xC0:
		props, err := in.one()
		if err != nil {
			return false, err
		}
		if !l.lz.setProps(props) {
			return false, ErrFormat
		}
		l.needsProps = false
	case l.needsProps:
		return false, ErrFormat
	case control >= 0xA0:
		l.lz.resetState()
	}
	if err := in.full(l.packed[:packed]); err != nil {
		return false, err
	}
	clear(l.packed[packed : packed+slack])
	out := l.room(size)
	if !l.lz.decode(l.window[:l.pos+size], l.pos, l.dict, l.packed[:packed+slack]) {
		return false, ErrFormat
	}
	l.pos += size
	l.ready = out
	return true, nil
}

// room returns the place of the next n bytes, moving the dictionary to the
// front when they do not fit behind it. It moves by a multiple of 16, as
// LZMA goes by the last four bits of a byte's position.
func (l *lzma2) room(n int) []byte {
	if l.pos+n > len(l.window) {
		by := (l.pos - min(l.dict, l.pos)) &^ 15
		copy(l.window, l.window[by:l.pos])
		l.pos -= by
	}
	return l.window[l.pos : l.pos+n]
}
