package webm

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"keepin.my.id/desktop/internal/clip"
)

// opus builds a WebM as YouTube's are: headers, the index, then clusters of
// ten seconds of 20 ms packets. Packet i holds its number. groups writes the
// packets as block groups, live clusters without a size.
func opus(seconds int, index, groups, live bool) []byte {
	const perCluster = 500
	n := seconds * 50
	dur := binary.BigEndian.AppendUint64(nil, math.Float64bits(float64(n*20)))
	ebml := elem(idEBML, elem(idDocType, []byte("webm")))
	info := elem(idInfo, cat(elem(idTimescale, []byte{0x0F, 0x42, 0x40}), elem(idDuration, dur), elem(idMuxingApp, []byte("test"))))
	head := append([]byte("OpusHead\x01\x02"), 0x38, 0x01, 0x80, 0xBB, 0, 0, 0, 0, 0)
	tracks := elem(idTracks, elem(idTrackEntry, cat(elem(idTrackNumber, []byte{1}), elem(idCodecID, []byte("A_OPUS")),
		elem(idCodecDelay, number(6_500_000)), elem(idCodecPrivate, head))))
	var clusters [][]byte
	for c := 0; c*perCluster < n; c++ {
		body := elem(idTimestamp, number(int64(c*perCluster*20)))
		for i := c * perCluster; i < min((c+1)*perCluster, n); i++ {
			b := cat([]byte{0x81}, binary.BigEndian.AppendUint16(nil, uint16((i-c*perCluster)*20)), []byte{0x80}, sound(i))
			if groups {
				body = append(body, elem(idBlockGroup, elem(idBlock, b))...)
			} else {
				body = append(body, elem(idSimpleBlock, b)...)
			}
		}
		e := elem(idCluster, body)
		if live {
			copy(e[4:], []byte{0x01, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF})
		}
		clusters = append(clusters, e)
	}
	cues := func(at int) []byte {
		var out []byte
		for c, e := range clusters {
			out = append(out, elem(idCuePoint, cat(elem(idCueTime, number(int64(c*perCluster*20))),
				elem(idCuePositions, cat(elem(idCueTrack, []byte{1}), elem(idCueCluster, number(int64(at)))))))...)
			at += len(e)
		}
		return elem(idCues, out)
	}
	front := cat(info, tracks)
	if index {
		front = append(front, cues(len(front)+len(cues(0)))...)
	}
	return cat(ebml, elem(idSegment, cat(front, bytes.Join(clusters, nil))))
}

func sound(i int) []byte {
	return append(binary.BigEndian.AppendUint32(nil, uint32(i)), bytes.Repeat([]byte{byte(i)}, 40)...)
}

func reads(b []byte, sent *int64) func(context.Context, int64, int64) ([]byte, int64, error) {
	return func(_ context.Context, off, n int64) ([]byte, int64, error) {
		if off >= int64(len(b)) {
			return nil, int64(len(b)), nil
		}
		got := b[off:min(off+n, int64(len(b)))]
		*sent += int64(len(got))
		return got, int64(len(b)), nil
	}
}

func save(t *testing.T, b []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "in.webm")
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// checkCut holds a cut file to the packets of the part: each is heard when
// the source has it, less the part's start.
func checkCut(t *testing.T, path string, part clip.Range, length time.Duration) {
	t.Helper()
	if _, err := File(path, "A_OPUS", length, 25*time.Millisecond); err != nil {
		t.Fatalf("%v: %v", part, err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, _ := f.Stat()
	s, err := scan(context.Background(), f, st.Size())
	if err != nil {
		t.Fatal(err)
	}
	es, _ := children(s.tracks)
	track, err := children(es[0].body)
	if err != nil {
		t.Fatal(err)
	}
	skip := time.Duration(binary.LittleEndian.Uint16(find(track, idCodecPrivate)[10:])) * time.Second / 48000
	delay := time.Duration(uintOf(find(track, idCodecDelay)))
	if (skip - delay).Abs() > time.Microsecond*25 {
		t.Errorf("%v: the header skips %v, the track %v", part, skip, delay)
	}
	if part.From > 100*time.Millisecond && delay < warmUp {
		t.Errorf("%v: only %v of warm-up", part, delay)
	}
	var end time.Duration
	for k, b := range s.blocks {
		data := make([]byte, b.size)
		if _, err := f.ReadAt(data, b.off); err != nil {
			t.Fatal(err)
		}
		i := int(binary.BigEndian.Uint32(data))
		if !bytes.Equal(data, sound(i)) {
			t.Fatalf("%v: packet %d differs", part, k)
		}
		const was = 6500 * time.Microsecond
		source := time.Duration(i)*20*time.Millisecond - was
		heard := time.Duration(b.at)*time.Millisecond - delay
		if d := source - part.From - heard; d.Abs() > 50*time.Microsecond {
			t.Fatalf("%v: packet %d heard at %v, want %v", part, i, heard, source-part.From)
		}
		end = heard + 20*time.Millisecond
	}
	if end < length-10*time.Millisecond || end > length+25*time.Millisecond {
		t.Errorf("%v: the sound ends at %v of %v", part, end, length)
	}
}

func TestCutAPart(t *testing.T) {
	ms := func(n int) time.Duration { return time.Duration(n) * time.Millisecond }
	for _, kind := range []struct{ groups, live bool }{{}, {groups: true}, {live: true}} {
		data := opus(60, true, kind.groups, kind.live)
		for _, part := range []clip.Range{{From: 0, To: ms(1000)}, {From: ms(12_345), To: ms(17_001)}, {From: ms(9_950), To: ms(30_000)}, {From: ms(20_000), To: ms(20_100)}, {From: ms(55_500), To: ms(99_000)}} {
			length := min(part.To, ms(60_000)) - part.From
			whole := filepath.Join(t.TempDir(), "whole.webm")
			if err := Cut(context.Background(), save(t, data), whole, part); err != nil {
				t.Fatalf("%+v %v: %v", kind, part, err)
			}
			checkCut(t, whole, part, length)

			var sent int64
			p, err := Plan(context.Background(), reads(data, &sent), part)
			if err != nil {
				t.Fatal(err)
			}
			if p.Audio != time.Minute || clip.Sum(p.Spans) > int64(len(data))*3/4 {
				t.Errorf("%v: %d of %d bytes, %v", part, clip.Sum(p.Spans), len(data), p.Audio)
			}
			var got []byte
			for _, s := range p.Spans {
				got = append(got, data[s.Off:s.Off+s.Len]...)
			}
			if !bytes.HasPrefix(got, p.Head) {
				t.Fatal("Head is not the start of the spans")
			}
			spans := filepath.Join(t.TempDir(), "spans.webm")
			if err := Cut(context.Background(), save(t, got), spans, part); err != nil {
				t.Fatalf("%+v %v from its spans: %v", kind, part, err)
			}
			a, _ := os.ReadFile(whole)
			b, _ := os.ReadFile(spans)
			if !bytes.Equal(a, b) {
				t.Errorf("%v: the spans give another file than the whole", part)
			}
		}
	}
}

func TestCutRefuses(t *testing.T) {
	part := clip.Range{From: 5 * time.Second, To: 6 * time.Second}
	var sent int64
	if _, err := Plan(context.Background(), reads(opus(20, false, false, false), &sent), part); !errors.Is(err, ErrNoIndex) {
		t.Errorf("no index: %v", err)
	}
	if _, err := Plan(context.Background(), reads([]byte("<html>"), &sent), part); !errors.Is(err, ErrNoIndex) {
		t.Errorf("no WebM: %v", err)
	}
	good := opus(20, true, false, false)
	late := clip.Range{From: 20 * time.Second, To: 30 * time.Second}
	if _, err := Plan(context.Background(), reads(good, &sent), late); !errors.Is(err, ErrOutside) {
		t.Errorf("late: %v", err)
	}
	out := filepath.Join(t.TempDir(), "o.webm")
	for name, c := range map[string]struct {
		data []byte
		part clip.Range
		want error
	}{
		"late":      {good, late, ErrOutside},
		"cut short": {good[:len(good)-20], part, ErrInvalid},
		"no packet": {sample(12.5, "A_OPUS"), part, ErrInvalid},
	} {
		if err := Cut(context.Background(), save(t, c.data), out, c.part); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := os.Stat(out); err == nil {
			t.Errorf("%s: a file is left", name)
		}
	}
	lost := errors.New("the network is gone")
	if _, err := Plan(context.Background(), func(context.Context, int64, int64) ([]byte, int64, error) { return nil, 0, lost }, part); err != lost {
		t.Errorf("a failed read: %v", err)
	}
}
