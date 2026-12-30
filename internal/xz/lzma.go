package xz

import "encoding/binary"

// The decoder of LZMA as its specification describes it
// (https://www.7-zip.org/sdk.html, lzma-specification.txt), over one chunk
// in memory at a time.

const (
	states      = 12
	posStates   = 16
	probInit    = 1 << 10
	firstMatch  = 2 // the shortest match
	alignBits   = 4
	lastDist    = 14 // distance slots from here on have direct bits
	distContext = 4
)

// lengths is the model of a match's length.
type lengths struct {
	choice [2]uint16
	low    [posStates][8]uint16
	mid    [posStates][8]uint16
	high   [256]uint16
}

// probs are the probabilities that LZMA learns, all of which start equal.
type probs struct {
	match    [states][posStates]uint16
	rep      [states]uint16
	repG0    [states]uint16
	repG1    [states]uint16
	repG2    [states]uint16
	rep0Long [states][posStates]uint16
	slot     [distContext][64]uint16
	dist     [1 + 128 - lastDist]uint16
	align    [1 << alignBits]uint16
	matchLen lengths
	repLen   lengths
	literal  [0x300 << 4]uint16
}

type lzma struct {
	lc, lp, pb uint
	state      int
	reps       [4]uint32 // the last distances, less one
	p          probs

	// The range decoder.
	rng, code uint32
	in        []byte
	at        int
}

// setProps takes a chunk's properties and starts the state anew.
func (l *lzma) setProps(b byte) bool {
	if b >= 9*5*5 {
		return false
	}
	l.lc, l.lp, l.pb = uint(b%9), uint(b/9%5), uint(b/45)
	if l.lc+l.lp > 4 {
		return false // more than LZMA2 allows
	}
	l.resetState()
	return true
}

func (l *lzma) resetState() {
	l.state, l.reps = 0, [4]uint32{}
	l.p.reset(0x300 << (l.lc + l.lp))
}

func (p *probs) reset(literals int) {
	fill := func(b []uint16) {
		for i := range b {
			b[i] = probInit
		}
	}
	for i := range states {
		fill(p.match[i][:])
		fill(p.rep0Long[i][:])
	}
	for _, b := range [][]uint16{p.rep[:], p.repG0[:], p.repG1[:], p.repG2[:], p.dist[:], p.align[:], p.literal[:literals]} {
		fill(b)
	}
	for i := range distContext {
		fill(p.slot[i][:])
	}
	for _, n := range []*lengths{&p.matchLen, &p.repLen} {
		fill(n.choice[:])
		fill(n.high[:])
		for i := range posStates {
			fill(n.low[i][:])
			fill(n.mid[i][:])
		}
	}
}

// bit decodes one bit by its probability.
func (l *lzma) bit(p *uint16) uint32 {
	if l.rng < 1<<24 {
		l.rng <<= 8
		l.code = l.code<<8 | uint32(l.in[l.at])
		l.at++
	}
	v := uint32(*p)
	bound := l.rng >> 11 * v
	if l.code < bound {
		l.rng = bound
		*p = uint16(v + (2048-v)>>5)
		return 0
	}
	l.rng -= bound
	l.code -= bound
	*p = uint16(v - v>>5)
	return 1
}

// tree decodes a number of n bits, its highest first.
func (l *lzma) tree(p []uint16, n int) uint32 {
	m := uint32(1)
	for range n {
		m = m<<1 | l.bit(&p[m])
	}
	return m - 1<<n
}

// reverse decodes a number of n bits, its lowest first.
func (l *lzma) reverse(p []uint16, n int) uint32 {
	m, v := uint32(1), uint32(0)
	for i := range n {
		b := l.bit(&p[m])
		m = m<<1 | b
		v |= b << i
	}
	return v
}

// direct decodes n bits that are as likely as not, the highest first.
func (l *lzma) direct(n int) uint32 {
	var v uint32
	for range n {
		if l.rng < 1<<24 {
			l.rng <<= 8
			l.code = l.code<<8 | uint32(l.in[l.at])
			l.at++
		}
		l.rng >>= 1
		b := uint32(0)
		if l.code >= l.rng {
			l.code -= l.rng
			b = 1
		}
		v = v<<1 | b
	}
	return v
}

func (l *lzma) length(n *lengths, posState int) int {
	if l.bit(&n.choice[0]) == 0 {
		return int(l.tree(n.low[posState][:], 3))
	}
	if l.bit(&n.choice[1]) == 0 {
		return 8 + int(l.tree(n.mid[posState][:], 3))
	}
	return 16 + int(l.tree(n.high[:], 8))
}

// distance decodes how far back a match of that length lies, less one.
func (l *lzma) distance(length int) uint32 {
	slot := l.tree(l.p.slot[min(length, distContext-1)][:], 6)
	if slot < 4 {
		return slot
	}
	bits := int(slot>>1 - 1)
	d := (2 | slot&1) << bits
	if slot < lastDist {
		return d + l.reverse(l.p.dist[d-slot:], bits)
	}
	d += l.direct(bits-alignBits) << alignBits
	return d + l.reverse(l.p.align[:], alignBits)
}

// literal decodes a byte whose context gave p. After a match, the byte at
// that match's distance (matched) tells what this one is likely not.
// The range decoder is written out here: most of the time is spent in it.
func (l *lzma) literal(p *[0x300]uint16, matched uint32, afterMatch bool) byte {
	rng, code, in, at := l.rng, l.code, l.in, l.at
	sym, offs := uint32(1), uint32(0)
	if afterMatch {
		offs = 0x100
	}
	for sym < 0x100 {
		matched <<= 1
		mb := matched & offs
		q := &p[offs+mb+sym]
		if rng < 1<<24 {
			rng <<= 8
			code = code<<8 | uint32(in[at])
			at++
		}
		v := uint32(*q)
		bound := rng >> 11 * v
		if code < bound {
			rng = bound
			*q = uint16(v + (2048-v)>>5)
			sym <<= 1
			offs &^= mb
		} else {
			rng -= bound
			code -= bound
			*q = uint16(v - v>>5)
			sym = sym<<1 | 1
			offs &= mb
		}
	}
	l.rng, l.code, l.at = rng, code, at
	return byte(sym)
}

// decode fills out from pos to its end from the chunk in, whose last slack
// bytes are none of it. It reports whether the chunk was sound: all of it
// taken, for exactly those bytes.
func (l *lzma) decode(out []byte, pos, dict int, in []byte) bool {
	end := len(in) - slack
	if end < 5 || in[0] != 0 {
		return false
	}
	l.in, l.at = in, 5
	l.rng, l.code = 0xFFFFFFFF, binary.BigEndian.Uint32(in[1:])
	p := &l.p
	posMask, lpMask := 1<<l.pb-1, 1<<l.lp-1
	state, reps := l.state, l.reps
	for pos < len(out) {
		if l.at > end {
			return false
		}
		posState := pos & posMask
		if l.bit(&p.match[state][posState]) == 0 {
			var prev, matched uint32
			if pos > 0 {
				prev = uint32(out[pos-1])
			}
			if state >= 7 {
				if int64(reps[0]) >= int64(pos) {
					return false
				}
				matched = uint32(out[pos-1-int(reps[0])])
			}
			ctx := (pos&lpMask)<<l.lc + int(prev>>(8-l.lc))
			out[pos] = l.literal((*[0x300]uint16)(p.literal[0x300*ctx:]), matched, state >= 7)
			pos++
			switch {
			case state < 4:
				state = 0
			case state < 10:
				state -= 3
			default:
				state -= 6
			}
			continue
		}
		var n int
		if l.bit(&p.rep[state]) == 0 {
			n = l.length(&p.matchLen, posState)
			reps[3], reps[2], reps[1] = reps[2], reps[1], reps[0]
			reps[0] = l.distance(n)
			state = after(state, 7)
		} else {
			short := false
			if l.bit(&p.repG0[state]) == 0 {
				short = l.bit(&p.rep0Long[state][posState]) == 0
			} else {
				var d uint32
				if l.bit(&p.repG1[state]) == 0 {
					d = reps[1]
				} else {
					if l.bit(&p.repG2[state]) == 0 {
						d = reps[2]
					} else {
						d, reps[3] = reps[3], reps[2]
					}
					reps[2] = reps[1]
				}
				reps[1], reps[0] = reps[0], d
			}
			if short {
				n = 1 - firstMatch
				state = after(state, 9)
			} else {
				n = l.length(&p.repLen, posState)
				state = after(state, 8)
			}
		}
		n += firstMatch
		back := int64(reps[0]) + 1
		if back > int64(pos) || back > int64(dict) || n > len(out)-pos {
			return false // also the end marker, which LZMA2 has no use for
		}
		from := pos - int(back)
		if int(back) >= n {
			copy(out[pos:pos+n], out[from:from+n])
		} else {
			for i := range n { // it overlaps itself, as a run does
				out[pos+i] = out[from+i]
			}
		}
		pos += n
	}
	l.state, l.reps = state, reps
	if l.rng < 1<<24 {
		l.code = l.code<<8 | uint32(l.in[l.at])
		l.at++
	}
	l.in = nil
	return l.at == end && l.code == 0
}

// after is the state after a match (7), a repeated one (8) or a repeated
// byte (9) that came after a symbol of that state.
func after(state, kind int) int {
	if state < 7 {
		return kind
	}
	return min(kind+3, 11)
}
