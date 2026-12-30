package mp4mux

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Eyevinn/mp4ff/mp4"

	"keepin.my.id/desktop/internal/clip"
	"keepin.my.id/desktop/internal/media/mp4check"
	"keepin.my.id/desktop/internal/media/mp4test"
)

// source is a file read as a server gives it: by ranges, counting them.
type source struct {
	path  string
	data  []byte
	reads int
	sent  int64
}

func remote(t *testing.T, path string) *source {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return &source{path: path, data: b}
}

func (s *source) read(_ context.Context, off, n int64) ([]byte, int64, error) {
	size := int64(len(s.data))
	if off >= size {
		return nil, size, nil
	}
	s.reads++
	b := s.data[off:min(off+n, size)]
	s.sent += int64(len(b))
	return bytes.Clone(b), size, nil
}

// fetch plans a part of the source and saves only its spans.
func (s *source) fetch(t *testing.T, want Want) (Input, clip.Piece) {
	t.Helper()
	p, err := Plan(context.Background(), s.read, want)
	if err != nil {
		t.Fatalf("Plan(%v): %v", want.Range, err)
	}
	var out []byte
	for _, sp := range p.Spans {
		out = append(out, s.data[sp.Off:sp.Off+sp.Len]...)
	}
	if !bytes.HasPrefix(out, p.Head) || len(p.Head) == 0 {
		t.Fatal("Head is not the start of the spans")
	}
	path := filepath.Join(t.TempDir(), "spans.mp4")
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatal(err)
	}
	return Input{Path: path, Spans: p.Spans}, p
}

// pictures is videoTrack with one frame at every moment, so that each can be
// looked for: I0 P4 B2 b1 b3 P5, shown two frames after it is decoded.
func pictures() mp4test.Track {
	v := videoTrack()
	v.CtoPattern = []int32{6000, 15000, 6000, 0, 3000, 6000}
	return v
}

func sec(s float64) time.Duration { return time.Duration(math.Round(s*1000)) * time.Millisecond }

// checkPart holds the written part to the synthetic tracks it was cut from:
// the samples shown in it are exactly those the source shows then, at the
// same moments less the part's start.
func checkPart(t *testing.T, out string, inputs []mp4test.Track, part clip.Range) *mp4check.Report {
	t.Helper()
	from, to := part.From.Seconds(), part.To.Seconds()
	want := mp4check.Expect{Part: true, Tolerance: 40 * time.Millisecond}
	for _, in := range inputs {
		length := sec(min(to, mp4test.PresentationEnd(in, 1000)) - from)
		if in.Video {
			want.Video, want.VideoDuration = true, length
		} else {
			want.Audio, want.AudioDuration = true, length
		}
	}
	rep, err := mp4check.File(out, want)
	if err != nil {
		t.Fatalf("%v: %v", part, err)
	}
	got, err := mp4test.ReadTracks(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(inputs) {
		t.Fatalf("%v: %d tracks, want %d", part, len(got), len(inputs))
	}
	for ti, in := range inputs {
		g, dur := got[ti], rep.Tracks[ti].Duration.Seconds()
		if in.Video && !g.Samples[0].Sync {
			t.Errorf("%v: the picture starts without a key frame", part)
		}
		at := map[string]float64{} // by payload, when it is shown
		for i, s := range g.Samples {
			at[string(s.Data)] = g.Times[i]
		}
		shown, all := 0, in.SamplesOf()
		for i, when := range mp4test.PresentationTimes(in, 1000) {
			s := all[i]
			long := float64(s.Dur) / float64(in.Timescale)
			// Samples touching the edges by less than the movie's millisecond
			// may fall on either side.
			if when+long <= from+0.001 || when >= from+dur-0.001 {
				continue
			}
			shown++
			w, ok := at[string(s.Data)]
			if !ok {
				t.Fatalf("%v: track %d lacks sample %d, shown at %.3f", part, ti, i, when)
			}
			if math.Abs(w-(when-from)) > 0.0011 {
				t.Fatalf("%v: track %d sample %d at %.4f s, want %.4f s", part, ti, i, w, when-from)
			}
		}
		if shown == 0 {
			t.Errorf("%v: track %d shows nothing", part, ti)
		}
	}
	return rep
}

var partsTried = []clip.Range{
	{From: 0, To: sec(1)},
	{From: sec(0.5), To: sec(1.5)},
	{From: sec(1), To: sec(2)}, // on a key frame
	{From: sec(1.999), To: sec(3.001)},
	{From: sec(2.345), To: sec(2.4)},
	{From: sec(3.7), To: sec(60)}, // past the end
	{From: 0, To: sec(60)},
}

func TestPartOfIndexedStreams(t *testing.T) {
	for _, sap := range []bool{true, false} {
		v, a := pictures(), audioTrack()
		a.PerFragment = 20
		vs := remote(t, write(t, "v.mp4", func(p string) error { return mp4test.WriteIndexed(p, v, sap) }))
		as := remote(t, write(t, "a.m4a", func(p string) error { return mp4test.WriteIndexed(p, a, sap) }))
		for i, part := range partsTried {
			t.Run(fmt.Sprintf("%v/%d", sap, i), func(t *testing.T) {
				vi, vp := vs.fetch(t, Want{Range: part, Video: true})
				ai, ap := as.fetch(t, Want{Range: part, Lead: vp.Start, Audio: true})
				if d := vp.Video - 4*time.Second; d.Abs() > 200*time.Millisecond || ap.Audio == 0 || vp.Start > part.From {
					t.Errorf("piece = %v, %v, %v", vp.Video, ap.Audio, vp.Start)
				}
				if part.To < 3*time.Second && clip.Sum(vp.Spans) >= int64(len(vs.data)) {
					t.Errorf("%d bytes of %d for %v", clip.Sum(vp.Spans), len(vs.data), part)
				}
				out := filepath.Join(t.TempDir(), "out.mp4")
				if _, err := Part(context.Background(), []Input{vi, ai}, out, part, Options{Video: true, Audio: true}); err != nil {
					t.Fatal(err)
				}
				checkPart(t, out, []mp4test.Track{v, a}, part)
				// The sound alone, with nothing but a frame before it.
				ai, _ = as.fetch(t, Want{Range: part, Lead: part.From, Audio: true})
				out = filepath.Join(t.TempDir(), "out.m4a")
				if _, err := Part(context.Background(), []Input{ai}, out, part, Options{Audio: true, AudioOnly: true}); err != nil {
					t.Fatal(err)
				}
				rep := checkPart(t, out, []mp4test.Track{a}, part)
				if s := rep.Audio().Start; s < -80*time.Millisecond {
					t.Errorf("%v of sound kept before the part", -s)
				}
			})
		}
		if vs.reads != len(partsTried) {
			t.Errorf("%d requests to plan %d parts", vs.reads, len(partsTried))
		}
	}
}

func TestPartOfAProgressiveSource(t *testing.T) {
	v, a := pictures(), audioTrack()
	v.Samples, a.Samples, v.SampleSize, a.SampleSize = 1200, 1722, 9_000, 700 // 40 s
	a.Edits, v.Edits[0].SegmentDuration = nil, 0
	for _, last := range []bool{false, true} {
		s := remote(t, write(t, "p.mp4", func(p string) error { return mp4test.WriteProgressive(p, last, v, a) }))
		for _, part := range []clip.Range{{From: sec(12.3), To: sec(15.1)}, {From: 0, To: sec(2)}, {From: sec(38.8), To: sec(99)}} {
			in, p := s.fetch(t, Want{Range: part, Lead: part.From, Video: true, Audio: true})
			if n := clip.Sum(p.Spans); n > int64(len(s.data))/4 {
				t.Errorf("%d bytes of %d for %v", n, len(s.data), part)
			}
			out := filepath.Join(t.TempDir(), "out.mp4")
			if _, err := Part(context.Background(), []Input{in}, out, part, Options{Video: true, Audio: true}); err != nil {
				t.Fatal(err)
			}
			checkPart(t, out, []mp4test.Track{v, a}, part)
			// The whole file, cut where it lies.
			out = filepath.Join(t.TempDir(), "out.m4a")
			if _, err := Part(context.Background(), []Input{{Path: s.path}}, out, part, Options{Audio: true, AudioOnly: true}); err != nil {
				t.Fatal(err)
			}
			checkPart(t, out, []mp4test.Track{a}, part)
		}
	}
}

// Another part than the one the spans were chosen for must not pass off
// bytes of one sample as those of another.
func TestPartNeedsItsBytes(t *testing.T) {
	v := pictures()
	v.SampleSize = 20_000
	s := remote(t, write(t, "p.mp4", func(p string) error { return mp4test.WriteProgressive(p, false, v) }))
	in, _ := s.fetch(t, Want{Range: clip.Range{From: sec(2), To: sec(2.5)}, Video: true})
	_, err := Part(context.Background(), []Input{in}, filepath.Join(t.TempDir(), "o.mp4"), clip.Range{From: 0, To: sec(3)}, Options{Video: true})
	if !errors.Is(err, ErrInput) {
		t.Errorf("err = %v", err)
	}
}

// A window of a source whose own times start at zero.
func TestPartOfAWindow(t *testing.T) {
	v := pictures()
	v.Edits = nil
	v.CtoPattern = nil
	p := write(t, "w.mp4", func(p string) error { return mp4test.WriteFragmented(p, v) })
	out := filepath.Join(t.TempDir(), "o.mp4")
	part := clip.Range{From: sec(101.5), To: sec(102.5)}
	if _, err := Part(context.Background(), []Input{{Path: p, At: 100 * time.Second}}, out, part, Options{Video: true}); err != nil {
		t.Fatal(err)
	}
	checkPart(t, out, []mp4test.Track{v}, clip.Range{From: sec(1.5), To: sec(2.5)})
}

// Tracks that do not start together keep their distance, and sound that is
// over before the part leaves a video without it.
func TestPartWithUnevenTracks(t *testing.T) {
	v, a := pictures(), audioTrack()
	a.Edits = []mp4.ElstEntry{{SegmentDuration: 700, MediaTime: -1, MediaRateInteger: 1}, {MediaTime: 0, MediaRateInteger: 1}}
	a.Samples = 60 // to 2.09 s
	p := write(t, "m.mp4", func(p string) error { return mp4test.WriteProgressive(p, false, v, a) })
	cut := func(part clip.Range) (string, *Result) {
		out := filepath.Join(t.TempDir(), "o.mp4")
		res, err := Part(context.Background(), []Input{{Path: p}}, out, part, Options{Video: true, Audio: true})
		if err != nil {
			t.Fatal(err)
		}
		return out, res
	}
	part := clip.Range{From: sec(0.4), To: sec(1.4)}
	out, _ := cut(part)
	rep, err := mp4check.File(out, mp4check.Expect{Part: true, Video: true, Audio: true, VideoDuration: time.Second, AudioDuration: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if d := rep.Audio().Start - 300*time.Millisecond; d.Abs() > 2*time.Millisecond {
		t.Errorf("the sound starts at %v", rep.Audio().Start)
	}
	if _, res := cut(clip.Range{From: sec(2.5), To: sec(3.5)}); len(res.Tracks) != 1 || res.Tracks[0].Handler != "vide" {
		t.Errorf("tracks = %+v", res.Tracks)
	}
}

func TestPartOutside(t *testing.T) {
	v := pictures()
	part := clip.Range{From: sec(4.2), To: sec(9)}
	for name, fn := range map[string]func(string) error{
		"indexed":     func(p string) error { return mp4test.WriteIndexed(p, v, true) },
		"progressive": func(p string) error { return mp4test.WriteProgressive(p, false, v) },
	} {
		s := remote(t, write(t, name, fn))
		if _, err := Plan(context.Background(), s.read, Want{Range: part, Video: true}); !errors.Is(err, ErrOutside) {
			t.Errorf("%s: Plan = %v", name, err)
		}
		out := filepath.Join(t.TempDir(), "o.mp4")
		if _, err := Part(context.Background(), []Input{{Path: s.path}}, out, part, Options{Video: true}); !errors.Is(err, ErrOutside) {
			t.Errorf("%s: Part = %v", name, err)
		}
		if _, err := os.Stat(out); err == nil {
			t.Errorf("%s: a file is left", name)
		}
	}
}

func TestPlanNeedsAnIndex(t *testing.T) {
	want := Want{Range: clip.Range{From: 0, To: time.Second}, Video: true}
	v := pictures()
	plain := remote(t, write(t, "f.mp4", func(p string) error { return mp4test.WriteFragmented(p, v) }))
	if _, err := Plan(context.Background(), plain.read, want); !errors.Is(err, ErrNoIndex) {
		t.Errorf("fragments without an index: %v", err)
	}
	for name, data := range map[string][]byte{"empty": {}, "text": []byte("<html>not a video, but a page</html>"), "cut": plain.data[:200]} {
		if _, err := Plan(context.Background(), (&source{data: data}).read, want); !errors.Is(err, ErrNoIndex) {
			t.Errorf("%s: %v", name, err)
		}
	}
	lost := errors.New("the network is gone")
	if _, err := Plan(context.Background(), func(context.Context, int64, int64) ([]byte, int64, error) { return nil, 0, lost }, want); err != lost {
		t.Errorf("a failed read: %v", err)
	}
}

// A video that players ignoring edit lists show from its key frame has its
// sound from there too.
func TestSoundStartsWithTheKeyFrame(t *testing.T) {
	v, a := pictures(), audioTrack()
	p := write(t, "m.mp4", func(p string) error { return mp4test.WriteProgressive(p, false, v, a) })
	out := filepath.Join(t.TempDir(), "o.mp4")
	part := clip.Range{From: sec(1.8), To: sec(2.5)}
	if _, err := Part(context.Background(), []Input{{Path: p}}, out, part, Options{Video: true, Audio: true}); err != nil {
		t.Fatal(err)
	}
	rep := checkPart(t, out, []mp4test.Track{v, a}, part)
	if d := rep.Video().Start - rep.Audio().Start; d < 0 || d > 60*time.Millisecond {
		t.Errorf("the picture's data starts at %v, the sound's at %v", rep.Video().Start, rep.Audio().Start)
	}
}

func TestJoinKeepsTheRequestsFew(t *testing.T) {
	var runs []clip.Span
	for i := range int64(200) {
		runs = append(runs, clip.Span{Off: (199 - i) * 300_000, Len: 1_000})
	}
	got := join(runs)
	if len(got) > maxSpans || len(got) == 0 {
		t.Fatalf("%d spans", len(got))
	}
	for i := range int64(200) {
		if _, ok := clip.Local(got, i*300_000, 1_000); !ok {
			t.Fatalf("run %d is lost", i)
		}
	}
}

// The sound asked for by its spans may begin later than the picture's key
// frame: it is kept from where it is there, and what the part holds is not
// touched by that.
func TestSoundKeptAsFarAsItGoes(t *testing.T) {
	v := mp4test.Track{Video: true, Timescale: 90000, Samples: 1800, Dur: 3000, GOP: 900, SampleSize: 50, PerFragment: 60} // a key frame every 30 s
	a := audioTrack()
	a.Samples, a.SampleSize, a.Edits = 2584, 3000, nil
	vp := write(t, "v.mp4", func(p string) error { return mp4test.WriteFragmented(p, v) })
	as := remote(t, write(t, "a.m4a", func(p string) error { return mp4test.WriteProgressive(p, false, a) }))
	part := clip.Range{From: sec(55), To: sec(57)}
	ai, _ := as.fetch(t, Want{Range: part, Lead: sec(45), Audio: true})
	out := filepath.Join(t.TempDir(), "o.mp4")
	if _, err := Part(context.Background(), []Input{{Path: vp}, ai}, out, part, Options{Video: true, Audio: true}); err != nil {
		t.Fatal(err)
	}
	checkPart(t, out, []mp4test.Track{v, a}, part)
	// Sound missing inside the part is still an error.
	if _, err := Part(context.Background(), []Input{{Path: vp}, ai}, filepath.Join(t.TempDir(), "o.mp4"),
		clip.Range{From: sec(30), To: sec(57)}, Options{Video: true, Audio: true}); !errors.Is(err, ErrInput) {
		t.Errorf("sound missing in the part: %v", err)
	}
}

// An index before each segment, of that one alone, tells neither where the
// part is nor that it lies outside.
func TestAnIndexOfOneSegmentIsNone(t *testing.T) {
	v := pictures()
	raw := remote(t, write(t, "v.mp4", func(p string) error { return mp4test.WriteFragmented(p, v) })).data
	long := uint32(v.PerFragment) * v.Dur
	var each, first bytes.Buffer
	for pos, n, i := 0, 0, 0; pos < len(raw); pos += n {
		n = int(binary.BigEndian.Uint32(raw[pos:]))
		if string(raw[pos+4:pos+8]) == "moof" {
			idx := &mp4.SidxBox{Version: 1, ReferenceID: 1, Timescale: v.Timescale, EarliestPresentationTime: uint64(i) * uint64(long), SidxRefs: []mp4.SidxRef{{
				ReferencedSize: uint32(n) + binary.BigEndian.Uint32(raw[pos+n:]), SubSegmentDuration: long, StartsWithSAP: 1, SAPType: 1}}}
			if err := idx.Encode(&each); err != nil {
				t.Fatal(err)
			}
			if i == 0 {
				idx.Encode(&first)
			}
			i++
		}
		each.Write(raw[pos : pos+n])
		first.Write(raw[pos : pos+n])
	}
	timeless := bytes.Clone(remote(t, write(t, "i.mp4", func(p string) error { return mp4test.WriteIndexed(p, v, true) })).data)
	at := bytes.Index(timeless, []byte("sidx")) + 4 + 28
	refs := int(binary.BigEndian.Uint16(timeless[at+2:]))
	for i := range refs {
		copy(timeless[at+4+12*i+4:], []byte{0, 0, 0, 0})
	}
	for name, data := range map[string][]byte{"each": each.Bytes(), "the first only": first.Bytes(), "no lengths": timeless} {
		for _, part := range []clip.Range{{From: 0, To: sec(3)}, {From: sec(2.5), To: sec(3.5)}} {
			if _, err := Plan(context.Background(), (&source{data: data}).read, Want{Range: part, Video: true}); !errors.Is(err, ErrNoIndex) {
				t.Errorf("%s, %v: %v", name, part, err)
			}
		}
	}
	// What else stands after the last segment is no matter.
	whole := remote(t, write(t, "w.mp4", func(p string) error { return mp4test.WriteIndexed(p, v, true) })).data
	whole = append(whole, 0, 0, 0, 8, 'm', 'f', 'r', 'a')
	if _, err := Plan(context.Background(), (&source{data: whole}).read, Want{Range: clip.Range{From: 0, To: sec(1)}, Video: true}); err != nil {
		t.Errorf("a box after the media: %v", err)
	}
}

// Media that its edit list leaves out at the end stays out of a part, had
// alone or cut from the whole file.
func TestPartEndsWithTheEditList(t *testing.T) {
	v := pictures()
	v.Edits = []mp4.ElstEntry{{SegmentDuration: 3200, MediaTime: 6000, MediaRateInteger: 1}} // of 4 s
	s := remote(t, write(t, "v.mp4", func(p string) error { return mp4test.WriteIndexed(p, v, true) }))
	part := clip.Range{From: sec(2.5), To: sec(4)}
	in, p := s.fetch(t, Want{Range: part, Video: true})
	if p.Video != sec(3.2) {
		t.Errorf("the picture ends at %v", p.Video)
	}
	for _, in := range []Input{in, {Path: s.path}} {
		out := filepath.Join(t.TempDir(), "o.mp4")
		if _, err := Part(context.Background(), []Input{in}, out, part, Options{Video: true}); err != nil {
			t.Fatal(err)
		}
		checkPart(t, out, []mp4test.Track{v}, part)
	}
	if _, err := Plan(context.Background(), s.read, Want{Range: clip.Range{From: sec(3.4), To: sec(4)}, Video: true}); !errors.Is(err, ErrOutside) {
		t.Errorf("a part of what is left out: %v", err)
	}
}
