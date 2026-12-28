package mp4mux

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"time"

	"github.com/Eyevinn/mp4ff/mp4"

	"keepin.my.id/desktop/internal/clip"
)

var (
	// ErrNoIndex marks a source that does not tell where a part of it is:
	// it must be had whole.
	ErrNoIndex = errors.New("mp4mux: no index of the media")
	// ErrOutside marks a part that begins after the media ends.
	ErrOutside = errors.New("mp4mux: the part lies outside the media")
)

// Input is a file to take tracks from.
type Input struct {
	Path string
	// Spans tells that the file holds only these bytes of a source, as Plan
	// chose them: nil for a whole file.
	Spans []clip.Span
	// At is where on the media's timeline the file's own begins, for one
	// that holds only a window of it.
	At time.Duration
}

// Part writes only a part of the kept tracks to out, without re-encoding.
// The picture is kept from the last key frame before the part and the sound
// from there too, for players that know no edit list; the edit lists have
// the others begin exactly. Sound that ended before the part is left out of
// a video.
func Part(ctx context.Context, inputs []Input, out string, part clip.Range, opt Options) (*Result, error) {
	if !part.Set() {
		return nil, fmt.Errorf("%w: no part", ErrInput)
	}
	return produce(ctx, inputs, out, opt, func(tracks []*track) ([]*planTrack, error) {
		laid, _, err := cutAll(tracks, part, part.From)
		if err != nil {
			return nil, err
		}
		for _, pt := range laid {
			st, err := pt.t.file.Stat()
			if err != nil {
				return nil, err
			}
			if err := pt.t.inside(st.Size()); err != nil {
				return nil, err
			}
		}
		return laid, nil
	})
}

// cutAll cuts the tracks, video first, as pick orders them. lead is where
// the sound's data begins, unless the picture's key frame is earlier; the
// start of what is kept is returned.
func cutAll(tracks []*track, part clip.Range, lead time.Duration) ([]*planTrack, time.Duration, error) {
	var out []*planTrack
	lead = min(lead, part.From)
	for _, t := range tracks {
		pt, start, err := t.cut(part, lead)
		if errors.Is(err, ErrOutside) && t.handler == "soun" && len(out) > 0 {
			continue
		}
		if err != nil {
			return nil, 0, err
		}
		if t.handler == "vide" {
			lead = min(lead, start)
		}
		out = append(out, pt)
	}
	return out, lead, nil
}

// clock relates a track's media time, counted from its first sample's
// decode time, to the media's timeline.
type clock struct {
	base  float64 // the time of media time zero, in seconds
	zero  int64
	scale float64
	// start and end bound the media time that is presented.
	start, end int64
}

func (c clock) media(d time.Duration) int64 {
	return c.zero + int64(math.Round((d.Seconds()-c.base)*c.scale))
}

func (c clock) movie(m int64) time.Duration {
	return max(0, time.Duration((c.base+float64(m-c.zero)/c.scale)*float64(time.Second)))
}

func (t *track) clock() (clock, error) {
	e, err := t.edit()
	if err != nil {
		return clock{}, err
	}
	c := clock{base: t.at.Seconds() + e.delay, zero: e.start - int64(t.origin), scale: float64(t.timescale)}
	c.start, c.end = max(c.zero, 0), int64(presentationEnd(t))
	if e.lasts > 0 {
		c.end = min(c.end, c.zero+int64(math.Round(e.lasts*c.scale)))
	}
	return c, nil
}

// cut lays out part of the track, and tells when the first sample it keeps
// is presented. Sound is kept from lead on.
func (t *track) cut(part clip.Range, lead time.Duration) (*planTrack, time.Duration, error) {
	c, err := t.clock()
	if err != nil {
		return nil, 0, err
	}
	want := c.media(part.From)
	lo, hi := max(want, c.start), min(c.media(part.To), c.end)
	segDur := math.Round(float64(hi-lo) / c.scale * MovieTimescale)
	if segDur < 1 {
		return nil, 0, ErrOutside
	}
	// The decode time of each sample, and the end of the last.
	dts := make([]int64, len(t.samples)+1)
	from := lo
	if t.handler == "soun" {
		from = min(lo, c.media(lead))
	}
	first, last := -1, -1
	for i, s := range t.samples {
		dts[i+1] = dts[i] + int64(s.dur)
		shown := dts[i] + int64(s.cto)
		if s.sync && shown <= from {
			first = i
		}
		if shown < hi {
			last = i
		}
	}
	switch {
	case first < 0 && !t.samples[0].sync:
		return nil, 0, fmt.Errorf("%w: no key frame before the part", ErrInput)
	case first < 0:
		first = 0
	case t.handler == "soun" && first > 0:
		first-- // a decoder of AAC needs the frame before to start clean
	}
	// The sound before the part is for players that know no edit list: it is
	// kept as far as the file's spans go, which were chosen for the part.
	for t.handler == "soun" && t.samples[first].off < 0 && first < len(t.samples)-1 && dts[first+1] <= lo {
		first++
	}
	last = max(last, first)
	at := lo - dts[first]
	for last+1 < len(t.samples) && dts[last+1]-dts[first] <= at {
		last++
	}
	kept := *t
	kept.samples = slices.Clone(t.samples[first : last+1])
	kept.origin, kept.edits = 0, nil
	kept.mediaDur = uint64(dts[last+1] - dts[first])
	start := c.movie(dts[first] + int64(t.samples[first].cto))
	if at < 0 {
		// Composition offsets below zero show the key frame before it is
		// decoded, and an edit list counts from zero.
		for i := range kept.samples {
			kept.samples[i].cto += int32(-at)
		}
		at = 0
	}
	return &planTrack{
		t: &kept, edited: true, mediaTime: at, segDur: uint64(segDur),
		delay: uint64(math.Round(float64(lo-want) / c.scale * MovieTimescale)),
	}, start, nil
}

// moovFirst reports that the file holds a progressive source's spans: its
// moov, then runs of its media.
func (in Input) moovFirst(f *os.File) bool {
	var head [8]byte
	if len(in.Spans) == 0 {
		return false
	}
	_, err := f.ReadAt(head[:], 0)
	return err == nil && string(head[4:]) == "moov"
}

func decodeMoov(r io.Reader) (*mp4.File, error) {
	box, err := mp4.DecodeBox(0, r)
	if err != nil {
		return nil, err
	}
	moov, ok := box.(*mp4.MoovBox)
	if !ok {
		return nil, errors.New("no moov")
	}
	return &mp4.File{Moov: moov}, nil
}

// local is where the byte the source has at off stands in the file, -1 when
// the file does not hold it.
func (in *inputFile) local(off int64) int64 {
	if in.Spans == nil {
		return off
	}
	if at, ok := clip.Local(in.Spans, off, 1); ok {
		return at
	}
	return -1
}

// localize moves the offsets of a progressive source's samples to where the
// file has them, -1 for those it lacks.
func (in *inputFile) localize(t *track) {
	if in.Spans == nil {
		return
	}
	for i, s := range t.samples {
		at, ok := clip.Local(in.Spans, s.off, int64(s.size))
		if !ok {
			at = -1
		}
		t.samples[i].off = at
	}
}

// Want is the part Plan looks for.
type Want struct {
	clip.Range
	// Lead is where the sound's data must begin: with the key frame of the
	// picture, when another source has that, else with the part.
	Lead         time.Duration
	Video, Audio bool
}

const (
	maxMoov  = 32 << 20
	maxIndex = 4 << 20
	maxBoxes = 64
	// firstRead is what most sources have their moov and index in.
	firstRead = 64 << 10
	// maxSpans bounds the requests a part takes; runs of media closer than
	// minGap are one.
	maxSpans = 8
	minGap   = 64 << 10
	// margin is the sound kept before its first frame, for the decoder.
	margin = 50 * time.Millisecond
)

// Plan finds the bytes of a source that hold a part of its media, reading
// only its boxes: a fragmented file's segments from its index (sidx), a
// progressive one's samples from its moov. ErrNoIndex tells that they do not
// say, ErrOutside that the media ends before; an error of read is returned as
// it is.
func Plan(ctx context.Context, read func(ctx context.Context, off, n int64) ([]byte, int64, error), want Want) (clip.Piece, error) {
	w := &window{ctx: ctx, read: read}
	var (
		off  int64
		moov *mp4.MoovBox
		head []byte // the source up to the end of its moov
	)
	for range maxBoxes {
		b, err := w.at(off, 16)
		if err != nil {
			return clip.Piece{}, err
		}
		if len(b) < 8 {
			break
		}
		size, typ := int64(binary.BigEndian.Uint32(b)), string(b[4:8])
		switch {
		case size == 1 && len(b) == 16:
			size = int64(binary.BigEndian.Uint64(b[8:]))
		case size == 0:
			size = w.size - off
		}
		if size < 8 || off+size > w.size || off == 0 && typ != "ftyp" {
			return clip.Piece{}, ErrNoIndex
		}
		switch {
		case typ == "moov" && moov == nil && size <= maxMoov:
			raw, err := w.at(off, size)
			if err != nil {
				return clip.Piece{}, err
			}
			box, err := mp4.DecodeBox(uint64(off), bytes.NewReader(raw))
			if err != nil {
				return clip.Piece{}, fmt.Errorf("%w: %v", ErrNoIndex, err)
			}
			moov = box.(*mp4.MoovBox)
			if moov.Mvhd == nil {
				return clip.Piece{}, ErrNoIndex
			}
			if moov.Mvex == nil {
				return planSamples(moov, clip.Span{Off: off, Len: size}, slices.Clone(raw), w.size, want)
			}
			if head, err = w.at(0, off+size); err != nil {
				return clip.Piece{}, err
			}
			head = slices.Clone(head)
		case typ == "sidx" && moov != nil && size <= maxIndex:
			raw, err := w.at(off, size)
			if err != nil {
				return clip.Piece{}, err
			}
			box, err := mp4.DecodeBox(uint64(off), bytes.NewReader(raw))
			if err != nil {
				return clip.Piece{}, fmt.Errorf("%w: %v", ErrNoIndex, err)
			}
			idx := box.(*mp4.SidxBox)
			if whole, err := w.indexed(idx); err != nil {
				return clip.Piece{}, err
			} else if !whole {
				return clip.Piece{}, ErrNoIndex
			}
			return planSegments(moov, idx, head, w.size, want)
		case typ == "moov", typ == "sidx", typ == "moof", typ == "mdat" && moov != nil:
			return clip.Piece{}, ErrNoIndex
		}
		off += size
	}
	return clip.Piece{}, ErrNoIndex
}

// window reads a source's boxes, keeping the last bytes got.
type window struct {
	ctx  context.Context
	read func(ctx context.Context, off, n int64) ([]byte, int64, error)
	off  int64
	b    []byte
	size int64
}

// at returns the n bytes at off, fewer at the end of the source.
func (w *window) at(off, n int64) ([]byte, error) {
	if off < w.off || off+n > w.off+int64(len(w.b)) {
		from, more := off, max(n, firstRead)
		var kept []byte
		if off >= w.off && off <= w.off+int64(len(w.b)) {
			kept = w.b[off-w.off:]
			from, more = off+int64(len(kept)), max(n-int64(len(kept)), firstRead)
		}
		b, size, err := w.read(w.ctx, from, more)
		if err != nil {
			return nil, err
		}
		if size > 0 {
			w.size = size
		}
		w.off, w.b = off, append(slices.Clip(kept), b...)
	}
	b := w.b[off-w.off:]
	return b[:min(n, int64(len(b)))], nil
}

// indexed reports an index of all segments: some files have one before each
// segment, of that one alone, which tells neither where the others are nor
// when the media ends.
func (w *window) indexed(idx *mp4.SidxBox) (bool, error) {
	end, lasts := int64(idx.AnchorPoint), uint64(0)
	for _, r := range idx.SidxRefs {
		end += int64(r.ReferencedSize)
		lasts += uint64(r.SubSegmentDuration)
	}
	if lasts == 0 || end <= 0 || end > w.size {
		return false, nil
	}
	b, err := w.at(end, 8)
	if err != nil || len(b) < 8 {
		return err == nil, err
	}
	switch string(b[4:]) {
	case "sidx", "styp", "moof", "emsg", "prft":
		return false, nil
	}
	return true, nil
}

// planSegments picks the segments of a fragmented source that hold the part.
func planSegments(moov *mp4.MoovBox, idx *mp4.SidxBox, head []byte, size int64, want Want) (clip.Piece, error) {
	in := &inputFile{size: size, mp4: &mp4.File{Moov: moov}}
	ref, err := in.reference(idx.ReferenceID)
	if err != nil {
		return clip.Piece{}, err
	}
	if idx.Timescale == 0 || len(idx.SidxRefs) == 0 {
		return clip.Piece{}, ErrNoIndex
	}
	e, err := ref.edit()
	if err != nil {
		return clip.Piece{}, err
	}
	// The index counts in media time, which the edit list moves.
	at := float64(idx.EarliestPresentationTime)/float64(idx.Timescale) - float64(e.start)/float64(ref.timescale) + e.delay
	from := want.From
	if want.Audio && !want.Video {
		from = min(from, want.Lead) - margin
	}
	saps := slices.ContainsFunc(idx.SidxRefs, func(r mp4.SidxRef) bool { return r.StartsWithSAP == 1 })
	var (
		pos        = int64(idx.AnchorPoint)
		begin, end int64
		start      float64
		over       bool
	)
	for i, r := range idx.SidxRefs {
		if r.ReferenceType != 0 {
			return clip.Piece{}, ErrNoIndex // an index of indexes
		}
		if i == 0 || at <= from.Seconds() && (r.StartsWithSAP == 1 || !saps) {
			begin, start = pos, at
		}
		pos += int64(r.ReferencedSize)
		at += float64(r.SubSegmentDuration) / float64(idx.Timescale)
		if !over {
			end = pos
		}
		over = over || at >= want.To.Seconds()
	}
	if e.lasts > 0 {
		at = min(at, e.delay+e.lasts) // the edit list ends before the media does
	}
	last := time.Duration(at * float64(time.Second))
	switch {
	case last <= want.From:
		return clip.Piece{}, ErrOutside
	case end <= begin || end > size || begin < int64(len(head)):
		return clip.Piece{}, ErrNoIndex
	}
	p := clip.Piece{
		Spans: []clip.Span{{Off: 0, Len: int64(len(head))}, {Off: begin, Len: end - begin}},
		Head:  head,
		Start: max(0, time.Duration(start*float64(time.Second))),
	}
	if ref.handler == "vide" {
		p.Video = last
	} else {
		p.Audio = last
	}
	return p, nil
}

// reference is the track an index counts in, without samples.
func (in *inputFile) reference(id uint32) (*track, error) {
	for _, trak := range in.mp4.Moov.Traks {
		if trak.Tkhd == nil || trak.Tkhd.TrackID != id && len(in.mp4.Moov.Traks) > 1 {
			continue
		}
		if trak.Mdia == nil || trak.Mdia.Mdhd == nil || trak.Mdia.Mdhd.Timescale == 0 || trak.Mdia.Hdlr == nil ||
			trak.Mdia.Minf == nil || trak.Mdia.Minf.Stbl == nil || trak.Mdia.Minf.Stbl.Stsd == nil {
			break
		}
		if err := checkSampleEntry(trak.Mdia.Minf.Stbl.Stsd); err != nil {
			return nil, err
		}
		t := &track{trak: trak, handler: trak.Mdia.Hdlr.HandlerType, timescale: trak.Mdia.Mdhd.Timescale, movieTimescale: in.mp4.Moov.Mvhd.Timescale}
		if trak.Edts != nil && len(trak.Edts.Elst) > 0 {
			t.edits = trak.Edts.Elst[0].Entries
		}
		return t, nil
	}
	return nil, ErrNoIndex
}

// planSamples picks the runs of a progressive source that hold the part's
// samples, by cutting its tracks as Part will.
func planSamples(moov *mp4.MoovBox, at clip.Span, raw []byte, size int64, want Want) (clip.Piece, error) {
	in := &inputFile{size: size, mp4: &mp4.File{Moov: moov}}
	all, err := in.tracks(0)
	if err != nil {
		return clip.Piece{}, err
	}
	tracks, err := pick(all, Options{Video: want.Video, Audio: want.Audio})
	if err != nil {
		return clip.Piece{}, err
	}
	laid, start, err := cutAll(tracks, want.Range, want.Lead)
	if err != nil {
		return clip.Piece{}, err
	}
	var runs []clip.Span
	for _, pt := range laid {
		for _, s := range pt.t.samples {
			if n := len(runs); n > 0 && runs[n-1].Off+runs[n-1].Len == s.off {
				runs[n-1].Len += int64(s.size)
				continue
			}
			runs = append(runs, clip.Span{Off: s.off, Len: int64(s.size)})
		}
	}
	p := clip.Piece{Spans: append([]clip.Span{at}, join(runs)...), Head: raw, Start: start}
	for _, t := range tracks {
		c, err := t.clock()
		if err != nil {
			return clip.Piece{}, err
		}
		if t.handler == "vide" {
			p.Video = c.movie(c.end)
		} else {
			p.Audio = c.movie(c.end)
		}
	}
	return p, nil
}

// join makes runs of bytes few enough to ask for: those with a small gap
// between them become one.
func join(runs []clip.Span) []clip.Span {
	slices.SortFunc(runs, func(a, b clip.Span) int {
		switch {
		case a.Off < b.Off:
			return -1
		case a.Off > b.Off:
			return 1
		}
		return 0
	})
	for gap := int64(minGap); ; gap *= 2 {
		var out []clip.Span
		for _, r := range runs {
			if n := len(out); n > 0 && r.Off <= out[n-1].Off+out[n-1].Len+gap {
				out[n-1].Len = max(out[n-1].Len, r.Off+r.Len-out[n-1].Off)
				continue
			}
			out = append(out, r)
		}
		if len(out) <= maxSpans {
			return out
		}
		runs = out
	}
}
