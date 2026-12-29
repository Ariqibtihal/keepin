package jobs

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"keepin.my.id/desktop/internal/apperr"
	"keepin.my.id/desktop/internal/engine"
	"keepin.my.id/desktop/internal/link"
	"keepin.my.id/desktop/internal/planner"
	"keepin.my.id/desktop/internal/platform"
)

// photoEngine saves a post of three pictures, in part when it is stopped.
type photoEngine struct {
	*fakeEngine
	got chan engine.Job
}

func album() *platform.Media {
	return &platform.Media{Platform: "douyin", ID: "42", Title: "Foto", PageURL: "https://www.douyin.com/note/42",
		Streams: platform.PhotoStreams([]platform.Photo{{URL: "https://p3.douyinpic.com/1?sig=secret"}, {URL: "https://p3.douyinpic.com/2?sig=secret"}, {URL: "https://p3.douyinpic.com/3?sig=secret"}})}
}

func (p *photoEngine) Lookup(context.Context, string) (*engine.Lookup, error) {
	m := album()
	return &engine.Lookup{Media: m, Options: planner.Options(m)}, nil
}

func (p *photoEngine) Run(ctx context.Context, job engine.Job, progress func(engine.Progress)) (*engine.Result, error) {
	n := len(job.Option.Streams)
	tracks := make([]engine.Track, n)
	tracks[0] = engine.Track{File: "src0.picture", Stored: 700, Total: 700}
	job.Saved(engine.Checkpoint{OptionID: job.Option.ID, Tracks: tracks})
	progress(engine.Progress{Stage: engine.StageDownloading, Done: 700, FilesDone: 1, FilesAll: n})
	p.got <- job
	select {
	case <-p.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	paths := []string{filepath.Join(job.Dir, "Foto (1).jpg"), filepath.Join(job.Dir, "Foto (3).webp")}
	return &engine.Result{Path: paths[0], Paths: paths, Size: 1500, Downloaded: 1500}, nil
}

// The pictures chosen stay chosen over a restart, with no address in the
// queue's file, and the job ends with all their files.
func TestPostOfPicturesOverARestart(t *testing.T) {
	eng := &photoEngine{newFake(), make(chan engine.Job, 4)}
	st := new(memStore)
	m := New(eng, 1)
	m.Store = st
	media := album()
	some, _ := planner.Options(media)[0].Pick([]int{1, 3})
	if _, err := m.AddChosen(media, some, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	// Other pictures of the post are another download, the same are not.
	if _, err := m.AddChosen(media, some, m.Snapshot()[0].Dir); err != ErrDuplicate {
		t.Errorf("the same choice again: %v", err)
	}
	<-eng.got
	js := waitFor(t, m, "one picture", func(js []Job) bool { return js[0].FilesDone == 1 })
	if f := js[0].Fraction(); f != 0.5 {
		t.Errorf("share done %v", f)
	}
	if err := m.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if raw := st.raw(); strings.Contains(raw, "secret") || strings.Contains(raw, "douyinpic") {
		t.Fatalf("the queue holds an address: %s", raw)
	}

	again := New(eng, 1)
	var saved []Job
	again.OnDone = func(j Job) { saved = append(saved, j) }
	again.Restore(st.saved(t))
	if j := again.Snapshot()[0]; j.State != Paused || j.FilesDone != 1 || j.FilesAll != 2 || j.OptionID != "photos-1.3" {
		t.Fatalf("restored %+v", j)
	}
	again.ResumeAll()
	job := <-eng.got
	if job.Option.ID != "photos-1.3" || len(job.Option.Streams) != 2 || job.Option.Streams[1].URL == "" || job.Resume == nil {
		t.Fatalf("run %+v", job.Option)
	}
	eng.release <- struct{}{}
	js = waitFor(t, again, "done", func(js []Job) bool { return js[0].State == Done })
	if len(js[0].Paths) != 2 || js[0].Size != 1500 || len(saved) != 1 || len(saved[0].Paths) != 2 {
		t.Errorf("done %+v", js[0])
	}
}

// A pasted link of pictures needs no choice for a video quality, and asks
// where only a sound was wanted.
func TestPastedPostOfPictures(t *testing.T) {
	for pref, want := range map[planner.Preference]State{planner.Up720: Downloading, planner.PrefMP3: NeedsAction} {
		eng := &photoEngine{newFake(), make(chan engine.Job, 4)}
		m := New(eng, 1)
		m.AddLines(link.Lines("https://www.douyin.com/note/42"), pref, t.TempDir())
		js := waitFor(t, m, string(want), func(js []Job) bool { return js[0].State == want })
		if want == NeedsAction && (js[0].Err != apperr.NoFormat || len(js[0].Options) != 1 || js[0].Options[0].Kind != planner.Photo) {
			t.Errorf("%s: %+v", pref, js[0])
		}
		_ = m.Shutdown(context.Background())
	}
}

// Names claimed again for some of the pictures are saved before the move.
func TestAnotherPictureNameIsSavedAtOnce(t *testing.T) {
	st := new(memStore)
	m := New(newCP(), 1)
	m.Store = st
	e := &entry{job: Job{ID: 1, Key: "ae1234", State: Finalizing}}
	m.entries = append(m.entries, e)
	for _, second := range []string{"A (2).jpg", "A (2) (2).jpg"} {
		files := []engine.File{{Out: "src0.picture", Final: "A (1).jpg"}, {Out: "src1.picture", Final: second}}
		m.checkpoint(e, e.gen, engine.Checkpoint{Out: "src0.picture", Final: "A (1).jpg", Files: files})
		if q := st.saved(t); len(q.Jobs) != 1 || !slices.Equal(q.Jobs[0].Resume.Files, files) {
			t.Fatalf("queue without %q: %+v", second, q)
		}
	}
}

// failingAlbum saves two pictures of three, tells of the first only, and fails.
type failingAlbum struct {
	*photoEngine
	err error
}

func (f *failingAlbum) Run(ctx context.Context, job engine.Job, progress func(engine.Progress)) (*engine.Result, error) {
	f.got <- job
	progress(engine.Progress{Stage: engine.StageDownloading, Done: 700, FilesDone: 1, FilesAll: 3})
	tracks := []engine.Track{{File: "src0.picture", Stored: 700}, {File: "src1.picture", Stored: 300}, {File: "src2.picture"}}
	job.Saved(engine.Checkpoint{OptionID: job.Option.ID, Tracks: tracks})
	if f.err != nil {
		return nil, f.err
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

// The files told as saved are those on disk: progress is told now and then,
// and a run that failed for good keeps none.
func TestFilesToldAreThoseOnDisk(t *testing.T) {
	eng := &failingAlbum{photoEngine: &photoEngine{newFake(), make(chan engine.Job, 4)}}
	m := New(eng, 1)
	media := album()
	j, err := m.AddChosen(media, planner.Options(media)[0], t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	<-eng.got
	waitFor(t, m, "two on disk", func([]Job) bool { m.mu.Lock(); defer m.mu.Unlock(); return stored(m.entries[0].cp) == 1000 })
	m.Pause(j.ID)
	js := waitFor(t, m, "paused", func(js []Job) bool { return js[0].State == Paused })
	if js[0].FilesDone != 2 || js[0].FilesAll != 3 || js[0].Done != 1000 {
		t.Errorf("paused with %d of %d files, %d bytes", js[0].FilesDone, js[0].FilesAll, js[0].Done)
	}
	eng.err = apperr.New(apperr.MediaInvalid, "a damaged picture")
	m.Resume(j.ID)
	<-eng.got
	waitFor(t, m, "failed", func(js []Job) bool { return js[0].State == Failed })
	m.mu.Lock()
	m.closed = true // nothing starts: the job waits
	m.mu.Unlock()
	m.Retry(j.ID)
	if j := m.Snapshot()[0]; j.State != Waiting || j.Done != 0 || j.FilesDone != 0 {
		t.Errorf("tried again it tells of %d files that went", j.FilesDone)
	}
}
