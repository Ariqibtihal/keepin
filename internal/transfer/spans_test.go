package transfer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"

	"keepin.my.id/desktop/internal/apperr"
	"keepin.my.id/desktop/internal/clip"
)

func pieces(data []byte, spans []clip.Span) []byte {
	var out []byte
	for _, s := range spans {
		out = append(out, data[s.Off:s.Off+s.Len]...)
	}
	return out
}

func TestReadKeepsNothingButTheRange(t *testing.T) {
	data := testData(5_000)
	var asked []string
	srv := rangeServer(t, data, func(w http.ResponseWriter, r *http.Request, first, last int64) bool {
		asked = append(asked, r.Header.Get("Range"))
		return false
	})
	d, src := newDL(srv), Source{URL: srv.URL}
	b, size, err := d.Read(context.Background(), &src, 1_200, 1_500, nil)
	if err != nil || size != 5_000 || !bytes.Equal(b, data[1_200:2_700]) {
		t.Fatalf("Read = %d bytes of %d, %v", len(b), size, err)
	}
	if want := []string{"bytes=1200-2199", "bytes=2200-2699"}; !slices.Equal(asked, want) {
		t.Errorf("asked %q, want %q", asked, want)
	}
	// Past the end there is only what is left, then nothing.
	b, _, err = d.Read(context.Background(), &src, 4_900, 500, nil)
	if err != nil || !bytes.Equal(b, data[4_900:]) {
		t.Fatalf("the tail = %d bytes, %v", len(b), err)
	}
	if b, _, err = d.Read(context.Background(), &src, 5_000, 10, nil); err != nil || len(b) != 0 {
		t.Fatalf("past the end = %d bytes, %v", len(b), err)
	}
}

func TestFetchSpans(t *testing.T) {
	data := testData(10_000)
	spans := []clip.Span{{Off: 0, Len: 300}, {Off: 2_500, Len: 2_400}, {Off: 9_990, Len: 10}}
	want := pieces(data, spans)
	// From nothing, inside each span, and at the joint of two.
	for _, start := range []int64{0, 120, 300, 1_777, 2_700, 2_705, 2_710} {
		var sent atomic.Int64
		srv := rangeServer(t, data, func(w http.ResponseWriter, r *http.Request, first, last int64) bool {
			sent.Add(last - first + 1)
			return false
		})
		f := tempFile(t)
		f.Write(want[:start])
		var got int64
		err := newDL(srv).FetchSpans(context.Background(), Source{URL: srv.URL, Size: 10_000}, spans, f, start, func(n int64) { got += n }, nil)
		if err != nil || !bytes.Equal(readAll(t, f), want) {
			t.Fatalf("from %d: %v", start, err)
		}
		if n := int64(len(want)) - start; got != n || sent.Load() != n {
			t.Errorf("from %d: progress %d, sent %d, want %d", start, got, sent.Load(), n)
		}
	}
}

// A dropped connection goes on where it broke, in the file and in the source.
func TestFetchSpansGoesOnAfterADrop(t *testing.T) {
	data := testData(6_000)
	spans := []clip.Span{{Off: 100, Len: 50}, {Off: 3_000, Len: 1_500}}
	drops := 0
	srv := rangeServer(t, data, func(w http.ResponseWriter, r *http.Request, first, last int64) bool {
		if first != 3_000 || drops > 0 {
			return false
		}
		drops++
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", first, last, len(data)))
		w.Header().Set("Content-Length", fmt.Sprint(last-first+1))
		w.WriteHeader(http.StatusPartialContent)
		w.Write(data[first : first+400])
		return true
	})
	f := tempFile(t)
	var saved []int64
	src := Source{URL: srv.URL, Size: 6_000, Saved: func(done, _ int64, _ Validators) { saved = append(saved, done) }}
	if err := newDL(srv).FetchSpans(context.Background(), src, spans, f, 0, nil, nil); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(readAll(t, f), pieces(data, spans)) || drops != 1 {
		t.Fatal("content differs")
	}
	for _, s := range saved {
		if s > 1_550 {
			t.Errorf("Saved heard %d, past the local file", s)
		}
	}
}

func TestFetchSpansRenewsTheURL(t *testing.T) {
	data := testData(4_000)
	srv := rangeServer(t, data, func(w http.ResponseWriter, r *http.Request, first, last int64) bool {
		if r.URL.Path == "/old" && first >= 2_000 {
			w.WriteHeader(http.StatusForbidden)
			return true
		}
		return false
	})
	spans := []clip.Span{{Off: 0, Len: 100}, {Off: 2_000, Len: 100}, {Off: 3_000, Len: 100}}
	renewals := 0
	f := tempFile(t)
	err := newDL(srv).FetchSpans(context.Background(), Source{URL: srv.URL + "/old", Size: 4_000}, spans, f, 0, nil, func(context.Context) (Source, error) {
		renewals++
		return Source{URL: srv.URL + "/new", Size: 4_000}, nil
	})
	if err != nil || renewals != 1 || !bytes.Equal(readAll(t, f), pieces(data, spans)) {
		t.Fatalf("%v, %d renewals", err, renewals)
	}
}

func TestSpansNeedAServerOfRanges(t *testing.T) {
	data := testData(3_000)
	spans := []clip.Span{{Off: 0, Len: 100}}
	whole := rangeServer(t, data, func(w http.ResponseWriter, r *http.Request, first, last int64) bool {
		w.Write(data)
		return true
	})
	f := tempFile(t)
	err := newDL(whole).FetchSpans(context.Background(), Source{URL: whole.URL}, spans, f, 0, nil, nil)
	if !errors.Is(err, ErrNoRanges) || len(readAll(t, f)) != 0 {
		t.Errorf("a whole file: %v", err)
	}
	if _, _, err := newDL(whole).Read(context.Background(), &Source{URL: whole.URL}, 0, 10, nil); !errors.Is(err, ErrNoRanges) {
		t.Errorf("Read of a whole file: %v", err)
	}
	// More than was asked for would put bytes in the place of the next span.
	more := rangeServer(t, data, func(w http.ResponseWriter, r *http.Request, first, last int64) bool {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", first, len(data)-1, len(data)))
		w.WriteHeader(http.StatusPartialContent)
		w.Write(data[first:])
		return true
	})
	err = newDL(more).FetchSpans(context.Background(), Source{URL: more.URL}, spans, tempFile(t), 0, nil, nil)
	if apperr.CodeOf(err) != apperr.RestartNeeded {
		t.Errorf("a longer range: %v", err)
	}
	short := rangeServer(t, data, nil)
	err = newDL(short).FetchSpans(context.Background(), Source{URL: short.URL}, []clip.Span{{Off: 2_900, Len: 200}}, tempFile(t), 0, nil, nil)
	if apperr.CodeOf(err) != apperr.RestartNeeded {
		t.Errorf("a source shorter than its index: %v", err)
	}
}

// Only the wanted segments are asked for, and the whole list is still what a
// renewed one is compared with.
func TestPartsOfAWindow(t *testing.T) {
	var asked atomic.Int32
	srv, src := partServer(t, 12, func(w http.ResponseWriter, r *http.Request) bool {
		asked.Add(1)
		return false
	})
	d := newDL(srv)
	parts, err := d.Parts(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	asked.Store(0)
	var got []string
	err = d.FetchParts(context.Background(), src, parts, 3, 7, func(i int, b []byte) error {
		got = append(got, string(b))
		return nil
	}, nil)
	if err != nil || asked.Load() != 4 {
		t.Fatalf("%v, %d segments asked for", err, asked.Load())
	}
	checkParts(t, got, 3, 7)
}
