package webm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"slices"
	"time"

	"keepin.my.id/desktop/internal/clip"
)

var (
	// ErrNoIndex marks a source that does not tell where its clusters are.
	ErrNoIndex = errors.New("webm: no index of the media")
	// ErrOutside marks a part that begins after the sound ends.
	ErrOutside = errors.New("webm: the part lies outside the media")
)

const (
	idMuxingApp    = 0x4D80
	idWritingApp   = 0x5741
	idTrackNumber  = 0xD7
	idCodecPrivate = 0x63A2
	idCodecDelay   = 0x56AA
	idTimestamp    = 0xE7
	idSimpleBlock  = 0xA3
	idBlockGroup   = 0xA0
	idBlock        = 0xA1
	idCues         = 0x1C53BB6B
	idCuePoint     = 0xBB
	idCueTime      = 0xB3
	idCuePositions = 0xB7
	idCueTrack     = 0xF7
	idCueCluster   = 0xF1

	// warmUp is the sound an Opus decoder needs before what it plays is
	// right (RFC 7845 4.6): it is kept, and hidden as its delay.
	warmUp = 80 * time.Millisecond
	// packet is more than one packet of sound lasts.
	packet = 120 * time.Millisecond
	// clusterSpan bounds an output cluster, and so how far a player seeks.
	clusterSpan = 5 * time.Second

	firstRead = 64 << 10
	maxHead   = 4 << 20
	maxBlock  = 1 << 20
)

// element is one element inside b: its ID and its content.
type element struct {
	id   int64
	raw  []byte // with its header
	body []byte
}

// children splits b into its elements. A last one cut short is an error.
func children(b []byte) ([]element, error) {
	r := &reader{r: bytes.NewReader(b), br: bufio.NewReader(bytes.NewReader(b))}
	var out []element
	for r.pos < int64(len(b)) {
		start := r.pos
		id, size, err := r.header()
		if err != nil || size < 0 || r.pos+size > int64(len(b)) {
			return nil, invalid("element at %d cut short", start)
		}
		out = append(out, element{id, b[start : r.pos+size], b[r.pos : r.pos+size]})
		if err := r.seek(r.pos + size); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func find(es []element, id int64) []byte {
	for _, e := range es {
		if e.id == id {
			return e.body
		}
	}
	return nil
}

// Plan finds the bytes of a WebM that hold a part of its sound, by the index
// (Cues) before its clusters. ErrNoIndex tells that there is none, ErrOutside
// that the sound ends before; an error of read is returned as it is.
func Plan(ctx context.Context, read func(ctx context.Context, off, n int64) ([]byte, int64, error), part clip.Range) (clip.Piece, error) {
	var (
		b    []byte
		size int64
	)
	for want := int64(firstRead); ; want *= 2 {
		more, total, err := read(ctx, int64(len(b)), want-int64(len(b)))
		if err != nil {
			return clip.Piece{}, err
		}
		b, size = append(b, more...), max(size, total)
		p, err := planCues(b, size, part)
		if errors.Is(err, io.ErrUnexpectedEOF) && len(more) > 0 && int64(len(b)) < size && want < maxHead {
			continue
		}
		if err != nil && !errors.Is(err, ErrOutside) {
			err = ErrNoIndex
		}
		return p, err
	}
}

// planCues is Plan over the start of the source; io.ErrUnexpectedEOF asks for
// more of it.
func planCues(b []byte, size int64, part clip.Range) (clip.Piece, error) {
	r := &reader{r: bytes.NewReader(b), br: bufio.NewReader(bytes.NewReader(b))}
	short := io.ErrUnexpectedEOF
	id, n, err := r.header()
	if err != nil || id != idEBML || n < 0 || r.pos+n > int64(len(b)) {
		return clip.Piece{}, invalid("no EBML header")
	}
	if err := r.seek(r.pos + n); err != nil {
		return clip.Piece{}, err
	}
	id, n, err = r.header()
	if err != nil || id != idSegment {
		return clip.Piece{}, invalid("no Segment")
	}
	origin, end := r.pos, size
	if n != unknownSize {
		end = min(end, origin+n)
	}
	scale, length := int64(1_000_000), 0.0
	type cue struct {
		at  time.Duration
		pos int64
	}
	var cues []cue
	for {
		start := r.pos
		id, n, err := r.header()
		if err != nil {
			return clip.Piece{}, short
		}
		if id == idCluster {
			if len(cues) == 0 || length <= 0 || scale <= 0 {
				return clip.Piece{}, ErrNoIndex
			}
			last := time.Duration(length * float64(scale))
			if part.From >= last {
				return clip.Piece{}, ErrOutside
			}
			from, to := cues[0].pos, end
			for i, c := range cues {
				if c.pos < start || c.pos >= end || i > 0 && c.pos < cues[i-1].pos {
					return clip.Piece{}, ErrNoIndex
				}
				if c.at <= part.From-warmUp-packet {
					from = c.pos
				}
				if c.at >= part.To+packet && c.pos > from {
					to = c.pos
					break
				}
			}
			return clip.Piece{
				Spans: []clip.Span{{Off: 0, Len: start}, {Off: from, Len: to - from}},
				Head:  bytes.Clone(b[:start]), Start: part.From, Audio: last,
			}, nil
		}
		if n == unknownSize {
			return clip.Piece{}, ErrNoIndex
		}
		if r.pos+n > int64(len(b)) {
			return clip.Piece{}, short
		}
		es := b[r.pos : r.pos+n]
		switch id {
		case idInfo:
			in, err := children(es)
			if err != nil {
				return clip.Piece{}, err
			}
			if v := find(in, idTimescale); v != nil {
				scale = int64(uintOf(v))
			}
			length = floatOf(find(in, idDuration))
		case idCues:
			points, err := children(es)
			if err != nil {
				return clip.Piece{}, err
			}
			for _, p := range points {
				in, err := children(p.body)
				if err != nil {
					return clip.Piece{}, err
				}
				at, err := children(find(in, idCuePositions))
				if err != nil {
					return clip.Piece{}, err
				}
				if pos := find(at, idCueCluster); p.id == idCuePoint && pos != nil {
					cues = append(cues, cue{time.Duration(int64(uintOf(find(in, idCueTime))) * scale), origin + int64(uintOf(pos))})
				}
			}
		}
		if err := r.seek(r.pos + n); err != nil {
			return clip.Piece{}, err
		}
	}
}

// block is one packet of sound.
type block struct {
	at   int64 // timestamp, in the file's units
	off  int64 // of the sound itself, after the block's header
	size int64
}

// source is what Cut read of a WebM.
type source struct {
	ebml, info, tracks []byte
	blocks             []block
}

// Cut writes the part of the sound of the WebM at in to out, without
// re-encoding. in may lack the clusters away from the part, as Plan leaves
// them out. The sound begins exactly at the part's start, and ends with the
// packet that holds its end.
func Cut(ctx context.Context, in, out string, part clip.Range) (err error) {
	f, err := os.Open(in)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	src, err := scan(ctx, f, st.Size())
	if err != nil {
		return err
	}
	o, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, o.Close())
		if err != nil {
			os.Remove(out)
		}
	}()
	w := bufio.NewWriterSize(o, 1<<18)
	if err := src.write(ctx, f, w, part); err != nil {
		return err
	}
	if err := w.Flush(); err != nil {
		return err
	}
	return o.Sync()
}

// scan reads the headers and finds every packet.
func scan(ctx context.Context, f io.ReadSeeker, size int64) (*source, error) {
	r := &reader{r: f, br: bufio.NewReader(f)}
	s := &source{}
	id, n, err := r.header()
	if err != nil || id != idEBML {
		return nil, invalid("no EBML header")
	}
	if s.ebml, err = r.payload(n); err != nil {
		return nil, err
	}
	if id, _, err = r.header(); err != nil || id != idSegment {
		return nil, invalid("no Segment")
	}
	base := int64(0) // the open cluster's timestamp
	for r.pos < size {
		if len(s.blocks)&1023 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		start := r.pos
		id, n, err := r.header()
		if err != nil {
			return nil, invalid("element at %d cut short", start)
		}
		// A cluster, or a group in it, is gone through as if its parts
		// stood in the Segment itself: one of unknown size too.
		if id == idCluster || id == idBlockGroup {
			continue
		}
		if n < 0 || r.pos+n > size {
			return nil, invalid("element at %d cut short", start)
		}
		body := r.pos
		switch id {
		case idInfo:
			s.info, err = r.payload(n)
		case idTracks:
			s.tracks, err = r.payload(n)
		case idTimestamp:
			var b []byte
			b, err = r.payload(n)
			base = int64(uintOf(b))
		case idSimpleBlock, idBlock:
			var head []byte
			if n < 4 || n > maxBlock {
				return nil, invalid("a block of %d bytes", n)
			}
			head, err = r.payload(4)
			// One track of a number under 128, so a header of four bytes.
			if err == nil && (head[0]&0x80 == 0 || head[3]&0x06 != 0) {
				return nil, invalid("a block of a kind Keepin does not cut")
			}
			if err == nil {
				s.blocks = append(s.blocks, block{base + int64(int16(binary.BigEndian.Uint16(head[1:]))), body + 4, n - 4})
			}
		}
		if err != nil {
			return nil, err
		}
		if err := r.seek(body + n); err != nil {
			return nil, err
		}
	}
	if s.info == nil || s.tracks == nil {
		return nil, invalid("no Info or Tracks")
	}
	return s, nil
}

// put writes an element with a size of eight bytes, so that it can be told
// before the content is.
func put(id int64, body []byte) []byte {
	return append(open(id, int64(len(body))), body...)
}

func open(id, size int64) []byte {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], uint64(id))
	out := bytes.TrimLeft(b[:], "\x00")
	return binary.BigEndian.AppendUint64(out, 1<<56|uint64(size))
}

func number(v int64) []byte { return binary.BigEndian.AppendUint64(nil, uint64(v)) }

// write puts together the new file: the sound from warmUp before the part,
// which the decoder's delay hides, in clusters of its own.
func (s *source) write(ctx context.Context, f io.ReaderAt, w io.Writer, part clip.Range) error {
	info, err := children(s.info)
	if err != nil {
		return err
	}
	scale := int64(1_000_000)
	if v := find(info, idTimescale); v != nil {
		scale = int64(uintOf(v))
	}
	if scale <= 0 {
		return invalid("timestamp scale %d", scale)
	}
	entries, err := children(s.tracks)
	if err != nil {
		return err
	}
	if len(entries) != 1 || entries[0].id != idTrackEntry {
		return invalid("%d tracks, expected one", len(entries))
	}
	track, err := children(entries[0].body)
	if err != nil {
		return err
	}
	head, no := find(track, idCodecPrivate), find(track, idTrackNumber)
	if len(no) == 0 || string(find(track, idCodecID)) != "A_OPUS" || len(head) < 19 || string(head[:8]) != "OpusHead" {
		return invalid("a track of a kind Keepin does not cut")
	}
	delay := time.Duration(binary.LittleEndian.Uint16(head[10:])) * time.Second / 48000
	// A packet's sound is heard from its timestamp less the delay on.
	shown := func(b block) time.Duration { return time.Duration(b.at*scale) - delay }
	first, last := -1, -1
	for i, b := range s.blocks {
		if i > 0 && b.at < s.blocks[i-1].at {
			return invalid("packets out of order")
		}
		if first < 0 || shown(b) <= part.From-warmUp {
			first = i
		}
		if shown(b) < part.To {
			last = i
		}
	}
	if last < first || last < 0 {
		return ErrOutside
	}
	kept, end := s.blocks[first:last+1], part.To
	if last == len(s.blocks)-1 {
		// The length of the last packet is not told: it is taken for that
		// of the one before.
		lasts := 20 * time.Millisecond
		if last > 0 {
			lasts = time.Duration((s.blocks[last].at - s.blocks[last-1].at) * scale)
		}
		end = min(end, shown(s.blocks[last])+lasts)
	}
	length := end - part.From
	if length <= 0 {
		return ErrOutside
	}
	hidden := max(part.From-shown(kept[0]), delay)
	// Sound that begins later than the part, or less before it than the
	// decoder's delay, keeps its distance.
	late := hidden - (part.From - shown(kept[0]))
	if hidden > time.Second || late > time.Second {
		return invalid("the sound before the part is missing")
	}
	zero := kept[0].at - int64(late)/scale // the source's time of the new one's 0

	newHead := bytes.Clone(head)
	binary.LittleEndian.PutUint16(newHead[10:], uint16(math.Round(hidden.Seconds()*48000)))
	var entry []byte
	for _, e := range track {
		switch e.id {
		case idCodecPrivate:
			entry = append(entry, put(idCodecPrivate, newHead)...)
		case idCodecDelay:
		default:
			entry = append(entry, e.raw...)
		}
	}
	entry = append(entry, put(idCodecDelay, number(int64(hidden)))...)
	told := put(idTimescale, number(scale))
	told = append(told, put(idDuration, binary.BigEndian.AppendUint64(nil, math.Float64bits(float64(length)/float64(scale))))...)
	for _, e := range info {
		if e.id == idMuxingApp || e.id == idWritingApp {
			told = append(told, e.raw...)
		}
	}

	// The clusters, their sizes and places, then the index of them.
	const blockHead = 1 + 8 + 4
	var clusters [][]block
	for _, b := range kept {
		n := len(clusters)
		if n == 0 || time.Duration((b.at-clusters[n-1][0].at)*scale) >= clusterSpan || b.at-clusters[n-1][0].at > math.MaxInt16 {
			clusters = append(clusters, nil)
			n++
		}
		clusters[n-1] = append(clusters[n-1], b)
	}
	stamp := func(c []block) []byte { return put(idTimestamp, number(c[0].at-zero)) }
	sizes := make([]int64, len(clusters))
	for i, c := range clusters {
		sizes[i] = int64(len(stamp(c)))
		for _, b := range c {
			sizes[i] += blockHead + b.size
		}
	}
	cues := func(at int64) []byte {
		var body []byte
		for i, c := range clusters {
			pos := slices.Concat(put(idCueTrack, no), put(idCueCluster, number(at)))
			body = append(body, put(idCuePoint, append(put(idCueTime, number(c[0].at-zero)), put(idCuePositions, pos)...))...)
			at += int64(len(open(idCluster, 0))) + sizes[i]
		}
		return put(idCues, body)
	}
	front := slices.Concat(put(idInfo, told), put(idTracks, put(idTrackEntry, entry)))
	at := int64(len(front) + len(cues(0)))
	front = append(front, cues(at)...)
	total := int64(len(front))
	for _, n := range sizes {
		total += int64(len(open(idCluster, 0))) + n
	}
	if _, err := w.Write(slices.Concat(put(idEBML, s.ebml), open(idSegment, total), front)); err != nil {
		return err
	}
	for i, c := range clusters {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := w.Write(append(open(idCluster, sizes[i]), stamp(c)...)); err != nil {
			return err
		}
		for _, b := range c {
			h := open(idSimpleBlock, b.size+4)
			h = append(h, 0x80|no[len(no)-1])
			h = binary.BigEndian.AppendUint16(h, uint16(b.at-c[0].at))
			h = append(h, 0x80) // a packet needs no other
			if _, err := w.Write(h); err != nil {
				return err
			}
			if n, err := io.Copy(w, io.NewSectionReader(f, b.off, b.size)); err != nil || n != b.size {
				return errors.Join(err, invalid("sound cut short"))
			}
		}
	}
	return nil
}
