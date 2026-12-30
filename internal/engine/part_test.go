package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"keepin.my.id/desktop/internal/apperr"
	"keepin.my.id/desktop/internal/clip"
	"keepin.my.id/desktop/internal/media/mp4check"
	"keepin.my.id/desktop/internal/media/mp4test"
	"keepin.my.id/desktop/internal/media/webm/webmtest"
	"keepin.my.id/desktop/internal/planner"
)

// minute gives f a video of a minute whose files tell where their segments
// are, as YouTube's do.
func minute(t *testing.T, f *fakeYouTube) (video, audio mp4test.Track) {
	t.Helper()
	video = mp4test.Track{Video: true, Timescale: 90000, Samples: 1800, Dur: 3000, GOP: 60,
		CtoPattern: []int32{6000, 15000, 6000, 0, 3000, 6000}, SampleSize: 900, PerFragment: 60}
	audio = mp4test.Track{Timescale: 44100, Samples: 2584, Dur: 1024, SampleSize: 300, PerFragment: 215, Mark: 1}
	for itag, tr := range map[string]mp4test.Track{"137": video, "140": audio} {
		p := filepath.Join(t.TempDir(), itag)
		if err := mp4test.WriteIndexed(p, tr, true); err != nil {
			t.Fatal(err)
		}
		f.files[itag], _ = os.ReadFile(p)
		f.durations[itag] = 60000
	}
	f.files["251"] = webmtest.Opus(60, true, false, false)
	f.durations["251"] = 60000
	return video, audio
}

func partJob(t *testing.T, e *Engine, option string, part clip.Range) Job {
	t.Helper()
	job := lookupJob(t, e, t.TempDir(), "ab10")
	lk, err := e.Lookup(context.Background(), job.Media.PageURL)
	if err != nil {
		t.Fatal(err)
	}
	if option != "" {
		opt, ok := planner.Find(lk.Options, option)
		if !ok {
			t.Fatalf("no option %q in %+v", option, lk.Options)
		}
		job.Option = opt
	}
	job.Part = part
	return job
}

var someSeconds = clip.Range{From: 20500 * time.Millisecond, To: 25250 * time.Millisecond}

// inTurn makes one call of fn end before the next: the tracks of a job tell of
// their progress side by side.
func inTurn(fn func(Progress)) func(Progress) {
	var mu sync.Mutex
	return func(p Progress) {
		mu.Lock()
		defer mu.Unlock()
		fn(p)
	}
}

// Only the bytes of the part are asked for, and the file is named after it.
func TestPartIsSavedAlone(t *testing.T) {
	f := newFake(t)
	minute(t, f)
	e := newEngine(f)
	job := partJob(t, e, "", someSeconds)
	var last Progress
	res, err := e.Run(context.Background(), job, inTurn(func(p Progress) {
		if p.Stage == StageDownloading {
			last = p
		}
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got := filepath.Base(res.Path); got != `Klip- uji 'Keepin' - Phase 1 (0.20,5-0.25,25).mp4` {
		t.Errorf("name = %q", got)
	}
	if d := res.Duration - someSeconds.Length(); d.Abs() > 2*time.Millisecond || res.MP4.Video() == nil || res.MP4.Audio() == nil {
		t.Errorf("%v of %+v", res.Duration, res.MP4)
	}
	all := int64(len(f.files["137"]) + len(f.files["140"]))
	if got := f.ranged.Load(); got > all/3 || last.Whole {
		t.Errorf("%d of %d bytes served, whole %v", got, all, last.Whole)
	}
	if last.Total == 0 || last.Done != last.Total || last.Total != res.Downloaded {
		t.Errorf("progress ended at %+v of %d", last, res.Downloaded)
	}
	if left, _ := os.ReadDir(job.Dir); len(left) != 1 {
		t.Errorf("%d entries left", len(left))
	}
}

func TestPartOfTheSoundAlone(t *testing.T) {
	f := newFake(t)
	minute(t, f)
	e := newEngine(f)
	converted := ""
	e.MP3 = func(_ context.Context, in, out string, _ func(int64)) error {
		converted = filepath.Ext(in)
		return os.WriteFile(out, mp3Frames(someSeconds.Length()), 0o600)
	}
	for option, all := range map[string]int{"a-m4a": len(f.files["140"]), "a-opus": len(f.files["251"]), "a-mp3": max(len(f.files["140"]), len(f.files["251"]))} {
		before := f.ranged.Load()
		job := partJob(t, e, option, someSeconds)
		res, err := e.Run(context.Background(), job, nil)
		if err != nil {
			t.Fatalf("%s: %v", option, err)
		}
		if d := res.Duration - someSeconds.Length(); d.Abs() > 60*time.Millisecond {
			t.Errorf("%s: lasts %v", option, res.Duration)
		}
		if got := f.ranged.Load() - before; got > int64(all)/2+64<<10 {
			t.Errorf("%s: %d of %d bytes served", option, got, all)
		}
		if !strings.Contains(res.Path, "(0.20,5-0.25,25)"+job.Option.Container.Ext()) {
			t.Errorf("%s: %s", option, res.Path)
		}
	}
	if converted == "" {
		t.Error("nothing converted")
	}
}

// A source without an index is had whole, which the progress tells, and cut
// here.
func TestPartOfASourceWithoutIndex(t *testing.T) {
	f := newFake(t)
	e := newEngine(f)
	job := partJob(t, e, "", clip.Range{From: 1500 * time.Millisecond, To: 2700 * time.Millisecond})
	whole := false
	res, err := e.Run(context.Background(), job, inTurn(func(p Progress) { whole = p.Whole }))
	if err != nil {
		t.Fatal(err)
	}
	if !whole || res.Downloaded != int64(len(f.files["137"])+len(f.files["140"])) {
		t.Errorf("whole %v, %d bytes", whole, res.Downloaded)
	}
	if d := res.Duration - job.Part.Length(); d.Abs() > 2*time.Millisecond {
		t.Errorf("lasts %v", res.Duration)
	}
}

// Stopped anywhere, a run goes on with the same bytes and ends with the very
// same file, through queue.json.
func TestStoppedPartGoesOn(t *testing.T) {
	f := newFake(t)
	minute(t, f)
	e := newEngine(f)
	whole, err := e.Run(context.Background(), partJob(t, e, "", someSeconds), nil)
	if err != nil {
		t.Fatal(err)
	}
	size := whole.Downloaded
	for _, after := range []int64{1, size / 3, size * 3 / 4} {
		job := partJob(t, e, "", someSeconds)
		ctx, cancel := context.WithCancelCause(context.Background())
		var sv saves
		job.Saved = func(cp Checkpoint) {
			if ctx.Err() != nil {
				return
			}
			sv.add(cp)
			var n int64
			for _, tr := range cp.Tracks {
				n += tr.Stored
			}
			if n >= after {
				cancel(ErrStopped)
			}
		}
		if _, err := e.Run(ctx, job, nil); err == nil {
			t.Fatal("not stopped")
		}
		kept, err := json.Marshal(sv.get())
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(kept), "http") {
			t.Fatalf("a URL is kept: %s", kept)
		}
		var cp Checkpoint
		if err := json.Unmarshal(kept, &cp); err != nil {
			t.Fatal(err)
		}
		before := f.ranged.Load()
		job.Resume, job.Saved = &cp, nil
		res, err := e.Run(context.Background(), job, nil)
		if err != nil {
			t.Fatalf("after %d: %v", after, err)
		}
		if fileHash(t, res.Path) != fileHash(t, whole.Path) {
			t.Errorf("after %d: the file differs", after)
		}
		if got := f.ranged.Load() - before; after > size/2 && got > size/2 {
			t.Errorf("after %d of %d: %d bytes served again", after, size, got)
		}
	}
}

// The URL refused while the index is read is renewed as any other is.
func TestPartRenewsItsURL(t *testing.T) {
	f := newFake(t)
	minute(t, f)
	e := newEngine(f)
	job := partJob(t, e, "a-m4a", someSeconds)
	f.refuse403.Store(1)
	if res, err := e.Run(context.Background(), job, nil); err != nil || res.Refreshes != 1 {
		t.Fatalf("%+v, %v", res, err)
	}
}

func TestPartOutsideTheVideo(t *testing.T) {
	f := newFake(t)
	minute(t, f)
	e := newEngine(f)
	for _, option := range []string{"", "a-m4a", "a-opus"} {
		job := partJob(t, e, option, clip.Range{From: 70 * time.Second, To: 80 * time.Second})
		_, err := e.Run(context.Background(), job, nil)
		if !apperr.Is(err, apperr.PartOutside) {
			t.Errorf("%q: %v", option, err)
		}
		if left, _ := os.ReadDir(job.Dir); len(left) != 0 {
			t.Errorf("%q: %v left", option, left)
		}
	}
	// To the end, and past it.
	job := partJob(t, e, "", clip.Range{From: 55 * time.Second, To: 99 * time.Second})
	res, err := e.Run(context.Background(), job, nil)
	if err != nil {
		t.Fatal(err)
	}
	if d := res.Duration - 5*time.Second; d.Abs() > 200*time.Millisecond {
		t.Errorf("lasts %v", res.Duration)
	}
}

// Of a playlist only the segments of the part are asked for.
func TestPartOfAPlaylist(t *testing.T) {
	part := clip.Range{From: 9 * time.Second, To: 13 * time.Second} // of 24 s in segments of 2 s
	e, job, served := playlistJob(t, t.TempDir(), "ab11", nil)
	job.Part = part
	var most, total int64
	whole, err := e.Run(context.Background(), job, inTurn(func(p Progress) {
		if p.Stage == StageDownloading {
			most, total = max(most, p.Done), p.Total
		}
	}))
	if err != nil {
		t.Fatal(err)
	}
	if n := served.Load(); n != 4 { // seconds 8 to 14, and the check of the last
		t.Errorf("%d segments served", n)
	}
	if total < 700000/12*2 || total > 700000/3 || most != total {
		t.Errorf("progress ended at %d of %d", most, total)
	}
	if d := whole.Duration - part.Length(); d.Abs() > 2*time.Millisecond {
		t.Errorf("lasts %v", whole.Duration)
	}
	if v := whole.MP4.Video(); v.Start > 0 || v.Start < -2100*time.Millisecond {
		t.Errorf("the picture's data starts at %v", v.Start)
	}

	e, job, served = playlistJob(t, t.TempDir(), "ab12", nil)
	job.Part = part
	ctx, cancel := context.WithCancelCause(context.Background())
	var sv saves
	job.Saved = func(cp Checkpoint) {
		if ctx.Err() == nil {
			sv.add(cp)
		}
		if p := cp.Tracks[0].Parts; p != nil && p.Parts == 2 {
			cancel(ErrStopped)
		}
	}
	if _, err := e.Run(ctx, job, nil); err == nil {
		t.Fatal("not stopped")
	}
	cp, before := sv.get(), served.Load()
	job.Resume, job.Saved = &cp, nil
	res, err := e.Run(context.Background(), job, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := served.Load() - before; n != 2 {
		t.Errorf("%d segments served to go on", n)
	}
	if fileHash(t, res.Path) != fileHash(t, whole.Path) {
		t.Error("the file differs")
	}
	if _, err := mp4check.File(res.Path, mp4check.Expect{Video: true, Audio: true, Part: true, VideoDuration: part.Length()}); err != nil {
		t.Error(err)
	}
}

// A server that sends everything from where it is asked for on gives no part
// alone, but it does give the whole file.
func TestPartFromAServerOfNoRanges(t *testing.T) {
	f := newFake(t)
	minute(t, f)
	f.toEnd.Store(true)
	e := newEngine(f)
	whole := false
	res, err := e.Run(context.Background(), partJob(t, e, "a-m4a", someSeconds), inTurn(func(p Progress) { whole = p.Whole }))
	if err != nil {
		t.Fatal(err)
	}
	if d := res.Duration - someSeconds.Length(); !whole || d.Abs() > 2*time.Millisecond {
		t.Errorf("whole %v, lasts %v", whole, res.Duration)
	}
}

// Sound in a file of its own that is over before the part leaves the picture
// without it, as it does in one file with the picture.
func TestPartAfterTheSound(t *testing.T) {
	for _, indexed := range []bool{true, false} {
		f := newFake(t)
		_, audio := minute(t, f)
		audio.Samples = 1723 // 40 s
		write := func(p string, tr mp4test.Track) error { return mp4test.WriteIndexed(p, tr, true) }
		if !indexed {
			write = func(p string, tr mp4test.Track) error { return mp4test.WriteProgressive(p, false, tr) }
		}
		p := filepath.Join(t.TempDir(), "a")
		if err := write(p, audio); err != nil {
			t.Fatal(err)
		}
		f.files["140"], _ = os.ReadFile(p)
		f.durations["140"] = 40000
		delete(f.files, "251")
		e := newEngine(f)
		part := clip.Range{From: 45 * time.Second, To: 50 * time.Second}
		res, err := e.Run(context.Background(), partJob(t, e, "", part), nil)
		if err != nil {
			t.Errorf("indexed %v: %v", indexed, err)
			continue
		}
		if d := res.Duration - part.Length(); d.Abs() > 2*time.Millisecond || res.MP4.Video() == nil || res.MP4.Audio() != nil {
			t.Errorf("indexed %v: %v of %+v", indexed, res.Duration, res.MP4)
		}
		// The sound alone has no such part.
		if _, err := e.Run(context.Background(), partJob(t, e, "a-m4a", part), nil); !apperr.Is(err, apperr.PartOutside) {
			t.Errorf("indexed %v: the sound alone: %v", indexed, err)
		}
	}
}
