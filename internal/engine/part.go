package engine

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"time"

	"keepin.my.id/desktop/internal/apperr"
	"keepin.my.id/desktop/internal/clip"
	"keepin.my.id/desktop/internal/components"
	"keepin.my.id/desktop/internal/media/mp4check"
	"keepin.my.id/desktop/internal/media/mp4mux"
	"keepin.my.id/desktop/internal/media/webm"
	"keepin.my.id/desktop/internal/planner"
	"keepin.my.id/desktop/internal/platform"
	"keepin.my.id/desktop/internal/platform/ytdlp"
	"keepin.my.id/desktop/internal/transfer"
)

// partSaved stands for the container of a result savePart made.
const partSaved planner.Container = "part"

// Cut tells which bytes of a source a track's file holds, for a job that
// saves only a part of the media. It is kept with the resume point: a run
// that goes on asks for the same ones.
type Cut struct {
	// Spans are the bytes of a file, one after another.
	Spans []clip.Span `json:"spans,omitempty"`
	// First and End are the first segment of a playlist and the one after
	// the last; At is where the first begins, and Size about how much they
	// hold.
	First int           `json:"first,omitempty"`
	End   int           `json:"end,omitempty"`
	At    time.Duration `json:"at,omitempty"`
	Size  int64         `json:"size,omitempty"`
	// Start is where on the media's timeline the saved picture begins.
	Start time.Duration `json:"start,omitempty"`
	// Video and Audio are where the source's tracks end, 0 when unknown.
	Video time.Duration `json:"video,omitempty"`
	Audio time.Duration `json:"audio,omitempty"`
}

// expected is how many bytes the job's sources come to, 0 when one does not
// tell. Of a part that is known once its bytes are found (planned).
func expected(job Job, tracks []Track, planned bool) int64 {
	var total int64
	for i, s := range job.Option.Streams {
		n := bytesOf(s)
		switch c := tracks[i].Cut; {
		case c != nil && c.Spans != nil:
			n = clip.Sum(c.Spans)
		case c != nil:
			n = c.Size
		case !planned && tracks[i].Stored == 0:
			n = 0
		}
		if n <= 0 {
			return 0
		}
		total += n
	}
	return total
}

// lead is how far before the part the sound is had when the picture's key
// frame is not known beforehand.
const lead = 10 * time.Second

// narrow finds, for each stream nothing is saved of yet, the bytes that hold
// the job's part, and saves the start of the file, which told them. A stream
// that does not tell is had whole (Cut nil). It returns how many URLs were
// renewed.
func (e *Engine) narrow(ctx context.Context, job Job, work string, streams []platform.Stream, parts [][]transfer.Part, validators []transfer.Validators, tracks []Track,
	renew func(context.Context, platform.Stream, string) (transfer.Source, error)) (int, error) {
	renewals, from := 0, job.Part.From
	video, audio := kept(job.Option)
	for i, s := range streams {
		t := &tracks[i]
		switch {
		case s.Fetcher == ytdlp.Route, t.Stored > 0:
		case s.Playlist != nil:
			c, err := segments(parts[i], job.Part, s.Playlist)
			if err != nil {
				return renewals, err
			}
			t.Cut = c
		default:
			src := transfer.Source{URL: s.URL, Header: s.Header, Size: s.Size, Identity: s.Identity, Chunk: transfer.DefaultChunk, DialNetwork: s.DialNetwork, Validators: validators[i]}
			refused := s.URL
			read := func(ctx context.Context, off, n int64) ([]byte, int64, error) {
				return e.Downloader.Read(ctx, &src, off, n, func(ctx context.Context) (transfer.Source, error) {
					renewals++
					next, err := renew(ctx, s, refused)
					refused = next.URL
					return next, err
				})
			}
			p, err := plan(ctx, read, s.Container, mp4mux.Want{Range: job.Part, Lead: from, Video: i == video, Audio: i == audio})
			if errors.Is(err, mp4mux.ErrOutside) && i == audio && i != video && video >= 0 {
				// Sound over before the part begins: the file itself tells
				// that to savePart, which leaves the picture without it.
				p, err = clip.Piece{}, nil
			}
			if err != nil {
				return renewals, err
			}
			streams[i].URL, streams[i].Header, streams[i].DialNetwork, validators[i] = src.URL, src.Header, src.DialNetwork, src.Validators
			if p.Spans == nil {
				break
			}
			if err := e.saveHead(filepath.Join(work, t.File), p.Head); err != nil {
				return renewals, err
			}
			t.Cut = &Cut{Spans: p.Spans, Start: p.Start, Video: p.Video, Audio: p.Audio}
			t.Stored, t.ETag, t.LastModified = int64(len(p.Head)), src.Validators.ETag, src.Validators.LastModified
			if s.Size == 0 {
				t.Total = src.Size
			}
		}
		if i == video {
			from = max(0, from-lead)
			if t.Cut != nil {
				from = min(job.Part.From, t.Cut.Start)
			}
		}
	}
	return renewals, nil
}

// kept are the streams the result's picture and sound come from, as mp4mux
// picks them: the first that has each. -1 is none.
func kept(opt planner.Option) (video, audio int) {
	video, audio = -1, -1
	if opt.Kind == planner.Video {
		video = slices.IndexFunc(opt.Streams, func(s platform.Stream) bool { return s.HasVideo() })
	}
	if !opt.NoAudio {
		audio = slices.IndexFunc(opt.Streams, func(s platform.Stream) bool { return s.HasAudio() })
	}
	return video, audio
}

// plan asks a file where the part is. No spans: it does not tell, and is had
// whole.
func plan(ctx context.Context, read func(context.Context, int64, int64) ([]byte, int64, error), container string, want mp4mux.Want) (clip.Piece, error) {
	var (
		p   clip.Piece
		err error
	)
	if container == "webm" {
		p, err = webm.Plan(ctx, read, want.Range)
	} else {
		p, err = mp4mux.Plan(ctx, read, want)
	}
	var told *apperr.Error
	switch {
	case err == nil:
		return p, nil
	case ctx.Err() != nil:
		return p, ctx.Err()
	case errors.Is(err, mp4mux.ErrOutside), errors.Is(err, webm.ErrOutside), errors.Is(err, mp4mux.ErrProtected):
		return p, partError(ctx, err)
	case errors.As(err, &told) && !errors.Is(err, transfer.ErrNoRanges):
		return p, err // the network's, or the server's
	}
	return clip.Piece{}, nil
}

// segments picks the segments of a playlist that hold the part, nil when it
// tells no lengths. The stated lengths are rounded: a segment more at either
// end makes sure of a key frame before the part, and of its end.
func segments(parts []transfer.Part, part clip.Range, all *platform.Playlist) (*Cut, error) {
	const slack = 250 * time.Millisecond
	c := &Cut{}
	var at, held time.Duration
	for i, p := range parts {
		if at <= part.From-slack {
			c.First, c.At, c.Start = i, at, at
		}
		if at < part.To+slack {
			c.End, held = i+1, at+p.Length
		}
		at += p.Length
	}
	switch {
	case at <= 0:
		return nil, nil
	case part.From >= at:
		return nil, partError(context.Background(), mp4mux.ErrOutside)
	}
	c.Size = int64(float64(all.Size) * float64(held-c.At) / float64(at))
	c.Video, c.Audio = at, at
	if all.Video > 0 {
		c.Video = all.Video
	}
	if all.Audio > 0 {
		c.Audio = all.Audio
	}
	return c, nil
}

// saveHead puts the start of a track's file on the disk.
func (e *Engine) saveHead(path string, head []byte) error {
	f, err := openTrack(path, 0)
	if err != nil {
		return err
	}
	_, err = f.Write(head)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return transfer.WriteError(err)
	}
	return nil
}

// savePart cuts the job's part out of the downloaded sources, without
// re-encoding, and holds the result to its length. An MP3 is converted from
// the part alone.
func (e *Engine) savePart(ctx context.Context, lease *components.Lease, job Job, paths []string, tracks []Track, work string, rep *reporter, res *Result) (string, error) {
	opt := job.Option
	ends := ends(job, paths, tracks)
	name := "out" + opt.Container.Ext()
	if opt.Container == planner.MP3 {
		name = "part." + opt.Streams[0].Container
	}
	out := filepath.Join(work, name)
	if err := fresh(ctx, out); err != nil { // what an earlier run left unfinished starts over
		return "", err
	}
	rep.stage(StageMuxing, 0, 0)
	var err error
	if filepath.Ext(name) == ".webm" {
		if err := webm.Cut(ctx, paths[0], out, job.Part); err != nil {
			return "", partError(ctx, err)
		}
		rep.stage(StageVerifying, 0, 0)
		length, tolerance := measure(job.Part, ends.AudioDuration)
		if res.WebM, err = webm.File(out, "A_OPUS", length, tolerance); err != nil {
			return "", apperr.Wrap(apperr.MediaInvalid, err, "result check")
		}
		res.Duration = res.WebM.Duration
	} else {
		in := make([]mp4mux.Input, len(paths))
		for i, p := range paths {
			in[i].Path = p
			if c := tracks[i].Cut; c != nil {
				in[i].Spans, in[i].At = c.Spans, c.At
			}
		}
		video := opt.Kind == planner.Video
		joined, err := mp4mux.Part(ctx, in, out, job.Part, mp4mux.Options{Now: e.Now, Video: video, Audio: !opt.NoAudio, AudioOnly: !video,
			Progress: func(done, total int64) { rep.update(StageMuxing, done, total) }})
		if err != nil {
			return "", partError(ctx, err)
		}
		rep.stage(StageVerifying, 0, 0)
		want := mp4check.Expect{Video: video, Audio: !opt.NoAudio, Part: true}
		want.AudioDuration, want.Tolerance = measure(job.Part, ends.AudioDuration)
		if video {
			length, tolerance := measure(job.Part, ends.VideoDuration)
			want.VideoDuration, want.Tolerance = length, max(tolerance, want.Tolerance)
			// The sound may be over before the part begins.
			if want.Audio && len(joined.Tracks) == 1 && ends.AudioDuration > 0 && ends.AudioDuration < job.Part.From+time.Second {
				want.Audio, want.AudioDuration = false, 0
			}
		}
		if res.MP4, err = mp4check.File(out, want); err != nil {
			return "", apperr.Wrap(apperr.MediaInvalid, err, "result check")
		}
		if err := confirmOffered(opt, res.MP4); err != nil {
			return "", err
		}
		res.Duration = res.MP4.Duration
	}
	if opt.Container != planner.MP3 {
		return out, nil
	}
	if out, res.MP3, err = e.toMP3(ctx, lease, opt, out, work, rep); err != nil {
		return "", err
	}
	res.MP4, res.WebM, res.Duration = nil, nil, res.MP3.Duration
	return out, nil
}

// ends is where the source's tracks end, 0 when nothing tells: as its index
// told, as its whole file does, or as the platform states.
func ends(job Job, paths []string, tracks []Track) mp4check.Expect {
	told := expectFor(job.Option, job.Media.Duration)
	own := expectFromSources(job.Option, paths)
	video, audio := kept(job.Option)
	pick := func(i int, cut func(*Cut) time.Duration, own time.Duration, d *time.Duration) {
		switch {
		case i < 0:
			*d = 0
		case tracks[i].Cut != nil && cut(tracks[i].Cut) > 0:
			*d = cut(tracks[i].Cut)
		case tracks[i].Cut == nil && own > 0:
			*d = own
		}
	}
	pick(video, func(c *Cut) time.Duration { return c.Video }, own.VideoDuration, &told.VideoDuration)
	pick(audio, func(c *Cut) time.Duration { return c.Audio }, own.AudioDuration, &told.AudioDuration)
	return told
}

// measure is how long the part of a track that ends at end must be, 0 when
// that is not known, and how close the result must come. A part inside the
// media is cut to the millisecond; one that reaches its end depends on how
// well that was stated.
func measure(part clip.Range, end time.Duration) (length, tolerance time.Duration) {
	const near = 500 * time.Millisecond
	switch {
	case end <= 0:
		return 0, 0
	case part.To <= end-near:
		return part.Length(), 0
	}
	return max(min(part.To, end)-part.From, time.Millisecond), near
}

// partError maps a failure to cut to its code.
func partError(ctx context.Context, err error) error {
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, mp4mux.ErrOutside), errors.Is(err, webm.ErrOutside):
		return apperr.Wrap(apperr.PartOutside, err, "cutting the part")
	case errors.Is(err, webm.ErrInvalid):
		return apperr.Wrap(apperr.MediaInvalid, err, "cutting the part")
	}
	return muxError(ctx, err)
}
