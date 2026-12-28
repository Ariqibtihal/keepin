package transfer

import (
	"context"
	"errors"
	"io"
	"os"

	"keepin.my.id/desktop/internal/apperr"
	"keepin.my.id/desktop/internal/clip"
)

// ErrNoRanges tells that the server sends the whole file, or all of it from
// where it is asked for on: a part of it cannot be got alone.
var ErrNoRanges = apperr.New(apperr.RestartNeeded, "the media server sends more than the bytes asked for")

// Read returns the n bytes of src at off, fewer at its end, and the size of
// the whole. src learns the size and the validators, which later answers are
// held to, and the URL refresh gave in place of a refused one. An answer that
// is the whole file is ErrNoRanges.
func (d *Downloader) Read(ctx context.Context, src *Source, off, n int64, refresh Refresh) ([]byte, int64, error) {
	if off < 0 || n <= 0 || src.Size > 0 && off >= src.Size {
		return nil, src.Size, nil
	}
	saved, part := src.Saved, src.part
	src.Saved, src.part = nil, true
	m, refreshes := &memory{}, 0
	_, err := d.fetch(ctx, src, m, 0, off, off+n, &refreshes, nil, refresh)
	src.Saved, src.part = saved, part
	if err != nil {
		return nil, src.Size, err
	}
	return m.b, src.Size, nil
}

// FetchSpans downloads only spans of src into dst, one after another without
// the gaps, from position start there: dst holds that many of their bytes
// already. Each is held to the source and tried again as Fetch does; Saved
// hears positions in dst.
func (d *Downloader) FetchSpans(ctx context.Context, src Source, spans []clip.Span, dst *os.File, start int64, progress func(int64), refresh Refresh) error {
	src.part = true
	at, refreshes := int64(0), 0
	for _, s := range spans {
		if skip := max(start-at, 0); skip < s.Len {
			if _, err := d.fetch(ctx, &src, dst, at+skip, s.Off+skip, s.Off+s.Len, &refreshes, progress, refresh); err != nil {
				return err
			}
			if src.Size > 0 && s.Off+s.Len > src.Size {
				return apperr.New(apperr.RestartNeeded, "the source is shorter than its index tells")
			}
		}
		at += s.Len
	}
	if err := dst.Sync(); err != nil {
		return WriteError(err)
	}
	return nil
}

// memory is a file of the few bytes Read keeps.
type memory struct {
	b   []byte
	pos int
}

func (m *memory) Write(p []byte) (int, error) {
	m.b = append(m.b[:m.pos], p...)
	m.pos = len(m.b)
	return len(p), nil
}

func (m *memory) Seek(off int64, whence int) (int64, error) {
	if whence != io.SeekStart || off < 0 || off > int64(len(m.b)) {
		return 0, errors.New("transfer: seeking outside of what was read")
	}
	m.pos = int(off)
	return off, nil
}

func (m *memory) Truncate(size int64) error {
	m.b = m.b[:min(size, int64(len(m.b)))]
	m.pos = min(m.pos, len(m.b))
	return nil
}

func (m *memory) Sync() error { return nil }
