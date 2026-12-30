package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io/fs"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"keepin.my.id/desktop/internal/engine"
	"keepin.my.id/desktop/internal/history"
	"keepin.my.id/desktop/internal/jobs"
	"keepin.my.id/desktop/internal/link"
	"keepin.my.id/desktop/internal/planner"
	"keepin.my.id/desktop/internal/platform"
)

// photoLooker finds a post of pictures, the second one a live photo, whose
// third picture does not load.
type photoLooker struct {
	*fakeLooker
	mu    sync.Mutex
	asked []int
}

func (f *photoLooker) Lookup(_ context.Context, text string) (*engine.Lookup, error) {
	l, err := link.ParseText(text)
	if err != nil {
		return nil, err
	}
	m := &platform.Media{Platform: "douyin", ID: l.ID, Title: "Pagi di pasar", Author: "Ibu Sari", PageURL: l.URL,
		Streams: platform.PhotoStreams([]platform.Photo{
			{URL: "https://p3.example/1.jpg", Width: 1080, Height: 1440},
			{URL: "https://p3.example/2.jpg", Width: 1080, Height: 1440, Clip: "https://v.example/2.mp4"},
			{URL: "https://p3.example/3.jpg", Width: 1080, Height: 1440},
		})}
	return &engine.Lookup{Link: l, Media: m, Options: planner.Options(m)}, nil
}

func (f *photoLooker) Photo(_ context.Context, _ *platform.Media, n int, accept func([]byte) error) ([]byte, error) {
	f.mu.Lock()
	f.asked = append(f.asked, n)
	f.mu.Unlock()
	if n == 3 {
		return nil, errors.New("gone")
	}
	b := paint(270, 360, n)
	return b, accept(b)
}

func (f *photoLooker) loaded() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Sorted(slices.Values(f.asked))
}

const noteURL = "https://www.douyin.com/note/7300000000000000001"

// A post of pictures shows no video formats. All of it is saved with one
// press, and the pictures load only to choose among them.
func TestPostOfPicturesIsChosenByPicture(t *testing.T) {
	for _, dark := range []bool{false, true} {
		name := map[bool]string{false: "terang", true: "gelap"}[dark]
		looker := &photoLooker{fakeLooker: &fakeLooker{}}
		h := newP4Harness(t, p4Opts{dark: dark, edit: func(d *Deps) { d.Looker = looker }})
		h.search(noteURL)
		h.until("result", func() bool { return h.tt.HasText("Foto × 3 · Klip × 1") })
		h.settle()
		h.shot("90-foto-" + name)
		for _, no := range []string{"Kualitas untuk video ini", "Audio", "Video"} {
			if h.has(no) {
				t.Errorf("a post of pictures offers %q", no)
			}
		}
		if got := looker.loaded(); len(got) != 0 {
			t.Errorf("pictures %v loaded before they were asked for", got)
		}
		if err := h.tt.Click("Unduh Foto × 3 · Klip × 1"); err != nil {
			t.Fatal(err)
		}
		h.until("queued", func() bool { return h.tt.HasText("Masuk antrean") })
		if err := h.tt.Click("Pilih foto"); err != nil {
			t.Fatal(err)
		}
		h.until("the pictures", func() bool { return slices.Equal(looker.loaded(), []int{1, 2, 3}) })
		h.settle()
		if err := h.reach("Foto live 2"); err != nil {
			t.Fatal(err)
		}
		h.until("two left", func() bool { return h.tt.HasText("Foto × 2") && h.tt.HasText("2 dari 3 foto dipilih") })
		h.settle()
		h.shot("91-foto-pilih-" + name)
		if err := h.tt.Click("Unduh Foto × 2"); err != nil {
			t.Fatal(err)
		}
		h.jobs.mu.Lock()
		added := slices.Clone(h.jobs.added)
		h.jobs.mu.Unlock()
		if !slices.Equal(added, []string{"photos", "photos-1.3"}) {
			t.Errorf("queued %q", added)
		}
		// Nothing chosen: Download is off, and says why.
		if err := h.reach("Kosongkan"); err != nil {
			t.Fatal(err)
		}
		h.until("why it is off", func() bool { return h.tt.HasText("Pilih minimal satu foto untuk mengaktifkan Unduh.") })
		if a, ok := h.tt.AccessNamed("Unduh kualitas terpilih"); !ok || !a.Disabled {
			t.Error("Download stays on with nothing chosen")
		}
		h.reach("Pilih semua")
		h.until("all again", func() bool { return h.tt.HasText("Foto × 3 · Klip × 1") })
		// A video after it has its formats again.
		h.app.m.d.Looker = looker.fakeLooker
		h.open(bunnyURL)
		h.until("the video", func() bool { return h.has("Kualitas untuk video ini") && h.has("Audio") })
	}
}

func photoJob(id int, st jobs.State) jobs.Job {
	m := &platform.Media{Streams: platform.PhotoStreams([]platform.Photo{
		{URL: "https://p3.example/1.jpg"}, {URL: "https://p3.example/2.jpg", Clip: "https://v.example/2.mp4"}})}
	j := p4Job(id, "Pagi di pasar", st)
	j.Platform, j.Option = "douyin", planner.Options(m)[0]
	return j
}

// saved is the path of a file named name in a folder of the system's.
func saved(name string) string {
	if filepath.Separator == '/' {
		return "/x/" + name
	}
	return `C:\x\` + name
}

// The size of a post is seldom known: the queue counts its files.
func TestQueueCountsThePicturesOfAPost(t *testing.T) {
	run, off := photoJob(1, jobs.Downloading), photoJob(2, jobs.Paused)
	run.Key, run.FilesDone, run.FilesAll, run.Done = "p1", 1, 3, 900_000
	off.Key, off.Title, off.FilesDone, off.FilesAll = "p2", "Dijeda", 2, 3
	h := newP4Harness(t, p4Opts{jobs: []jobs.Job{run, off}, pics: &fakePictures{data: map[string][]byte{}}})
	h.tt.Key(ui.Cmd, ui.KeyJ)
	h.until("the count", func() bool {
		return h.tt.HasText("Mengunduh · Foto × 2 · Klip × 1 · 900 KB diterima · 1 dari 3 file")
	})
	if !h.tt.HasText("Dijeda · Foto × 2 · Klip × 1 · 2 dari 3 file tersimpan") {
		t.Errorf("a paused post does not say how far it got: %q", h.tt.Texts())
	}
	h.shot("92-antrean-foto")
	if !h.has("Pratinjau Pagi di pasar") {
		t.Error("the name of a post ends in a file type it does not have")
	}
	if !stoppedPart(off) || off.Fraction() < 0.6 {
		t.Error("a paused post does not show how far it got")
	}
}

// The preview of a saved post goes through its files: pictures show, the
// clip of a live photo plays, and the entry stays while one file is there.
func TestPreviewGoesThroughThePicturesOfAPost(t *testing.T) {
	paths := []string{saved("Pasar (1).jpg"), saved("Pasar (2).heic"), saved("Pasar (2).mp4")}
	hist := &fakeHistory{entries: []history.Entry{{Key: "p", Title: "Pasar", Platform: "douyin", Format: "JPG × 1",
		Size: 5e6, Path: paths[0], Files: history.Names(paths), At: p4Now}}}
	f := newFakePlayback()
	var played, read, shown []string
	var mu sync.Mutex
	h := newP4Harness(t, p4Opts{hist: hist, missing: map[string]bool{}, play: func(string) error { return nil }, edit: func(d *Deps) {
		d.Playback = func(p string) (Playback, error) { played = append(played, p); return f, nil }
		d.Reveal = func(p string) error { shown = append(shown, p); return nil }
		d.ReadPicture = func(p string) ([]byte, error) {
			mu.Lock()
			defer mu.Unlock()
			read = append(read, p)
			if p == paths[1] {
				return []byte("no decoder"), nil
			}
			return paint(600, 800, 1), nil
		}
	}})
	h.tt.Key(ui.Cmd, ui.KeyH)
	h.until("history", func() bool { return h.has("Pratinjau Pasar") })
	h.tt.Click("Pratinjau Pasar")
	h.until("the first picture", func() bool { return h.tt.HasText("File 1 dari 3") && h.app.m.still.Peek().bm != nil })
	h.settle()
	h.shot("93-pratinjau-foto")
	if h.has("Putar") {
		t.Error("a picture offers to play")
	}
	h.tt.Click("Berikutnya")
	h.until("one Windows has no decoder for", func() bool {
		return h.tt.HasText("File 2 dari 3") && h.tt.HasText("Gambar ini tidak bisa ditampilkan di sini, tetapi filenya utuh. Coba Buka di aplikasi lain.")
	})
	h.tt.Click("Berikutnya")
	h.until("the clip", func() bool { return h.tt.HasText("File 3 dari 3") && h.has("Putar") })
	h.tt.Click("Putar")
	h.until("playing", func() bool { return h.has("Jeda") })
	h.tt.Click("Buka folder")
	h.tt.Click("Sebelumnya")
	h.until("the clip stops", func() bool { return h.tt.HasText("File 2 dari 3") && f.closed == 1 })
	h.tt.Click("Tutup")
	if !slices.Equal(played, paths[2:]) || !slices.Equal(shown, paths[2:]) {
		t.Errorf("played %q, revealed %q", played, shown)
	}
}

// A picture of the queue that was deleted is not called whole.
func TestDeletedPictureIsNotCalledWhole(t *testing.T) {
	j := photoJob(1, jobs.Done)
	j.Key, j.Path, j.Size = "p1", saved("Pasar (1).jpg"), 900
	j.Paths = []string{j.Path, saved("Pasar (2).jpg")}
	h := newP4Harness(t, p4Opts{jobs: []jobs.Job{j}, pics: &fakePictures{data: map[string][]byte{}}, edit: func(d *Deps) {
		d.ReadPicture = func(string) ([]byte, error) { return nil, &fs.PathError{Op: "stat", Err: fs.ErrNotExist} }
	}})
	h.tt.Key(ui.Cmd, ui.KeyJ)
	h.until("queue", func() bool { return h.has("Pratinjau Pagi di pasar") })
	h.tt.Click("Pratinjau Pagi di pasar")
	h.until("that it is gone", func() bool { return h.tt.HasText("Berkas tidak ditemukan") })
	if h.app.m.stillErr.Peek() {
		t.Error("a deleted picture is called whole")
	}
}

func TestEntryOfAPostStaysWhileAFileIsThere(t *testing.T) {
	paths := []string{saved("Pasar (1).jpg"), saved("Pasar (2).jpg")}
	entry := history.Entry{Key: "p", Title: "Pasar", Platform: "douyin", Path: paths[0], Files: history.Names(paths), At: p4Now}
	var shown []string
	open := func(missing map[string]bool) *harness {
		h := newP4Harness(t, p4Opts{hist: &fakeHistory{entries: []history.Entry{entry}}, missing: missing,
			edit: func(d *Deps) { d.Reveal = func(p string) error { shown = append(shown, p); return nil } }})
		h.tt.Key(ui.Cmd, ui.KeyH)
		h.until("history", func() bool { return h.has("Pratinjau Pasar") })
		h.until("the check", func() bool { return len(h.app.m.missing.Peek()) == len(missing) })
		return h
	}
	h := open(map[string]bool{paths[0]: true})
	if h.tt.HasText("Berkas tidak ditemukan") {
		t.Error("one picture gone counts as all of them")
	}
	if h.tt.Click("Buka folder Pasar"); !slices.Equal(shown, paths[1:]) {
		t.Errorf("revealed %q", shown)
	}
	if h = open(map[string]bool{paths[0]: true, paths[1]: true}); !h.tt.HasText("Berkas tidak ditemukan") {
		t.Error("nothing says that all of them are gone")
	}
}

// Flipping quickly through large pictures reads one at a time, and none of
// those passed by.
func TestPreviewReadsOnePictureAtATime(t *testing.T) {
	var paths []string
	for i := range 6 {
		paths = append(paths, saved(fmt.Sprintf("Pasar (%d).jpg", i+1)))
	}
	hist := &fakeHistory{entries: []history.Entry{{Key: "p", Title: "Pasar", Platform: "douyin", Format: "JPG × 6",
		Size: 5e6, Path: paths[0], Files: history.Names(paths), At: p4Now}}}
	var mu sync.Mutex
	var read []string
	at, most := 0, 0
	hold := make(chan struct{})
	h := newP4Harness(t, p4Opts{hist: hist, missing: map[string]bool{}, edit: func(d *Deps) {
		d.ReadPicture = func(p string) ([]byte, error) {
			mu.Lock()
			read = append(read, p)
			at++
			most = max(most, at)
			mu.Unlock()
			<-hold
			mu.Lock()
			at--
			mu.Unlock()
			return paint(60, 80, 1), nil
		}
	}})
	h.tt.Key(ui.Cmd, ui.KeyH)
	h.until("history", func() bool { return h.has("Pratinjau Pasar") })
	h.tt.Click("Pratinjau Pasar")
	h.until("the first being read", func() bool { mu.Lock(); defer mu.Unlock(); return len(read) == 1 })
	for i := 2; i <= 6; i++ {
		h.tt.Click("Berikutnya")
		h.until("the next page", func() bool { return h.tt.HasText(fmt.Sprintf("File %d dari 6", i)) })
	}
	time.Sleep(50 * time.Millisecond)
	close(hold)
	h.until("the last picture", func() bool { st := h.app.m.still.Peek(); return st.path == paths[5] && st.bm != nil })
	mu.Lock()
	defer mu.Unlock()
	if most != 1 || !slices.Equal(read, []string{paths[0], paths[5]}) {
		t.Errorf("%d at once, read %q", most, read)
	}
}

// A picture that would take too much memory keeps its number.
func TestTooLargeAPictureIsNotDrawnToChoose(t *testing.T) {
	var large, small bytes.Buffer
	_ = jpeg.Encode(&large, image.NewGray(image.Rect(0, 0, 8000, 5100)), nil)
	_ = jpeg.Encode(&small, image.NewGray(image.Rect(0, 0, 800, 510)), nil)
	for b, shows := range map[*bytes.Buffer]bool{&large: false, &small: true} {
		m := &platform.Media{Streams: platform.PhotoStreams([]platform.Photo{{URL: "https://p3.example/1.jpg"}})}
		p := PostPhotos(&engine.Lookup{Media: m, Options: planner.Options(m)}, onePicture(b.Bytes()), nil, nil, nil)
		if bm, err := p.load(context.Background(), 1); (bm != nil) != shows || (err == nil) != shows {
			t.Errorf("%d bytes: %v, %v", b.Len(), bm, err)
		}
	}
}

type onePicture []byte

func (o onePicture) Photo(_ context.Context, _ *platform.Media, _ int, accept func([]byte) error) ([]byte, error) {
	if err := accept(o); err != nil {
		return nil, err
	}
	return o, nil
}
