package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"keepin.my.id/desktop/cmd/keepin-mobile/phone"
	"keepin.my.id/desktop/internal/engine"
	"keepin.my.id/desktop/internal/history"
	"keepin.my.id/desktop/internal/jobs"
	"keepin.my.id/desktop/internal/planner"
	"keepin.my.id/desktop/internal/platform"
	"keepin.my.id/desktop/internal/settings"
)

// photoEngine finds a post of three pictures, the second one a live photo,
// and saves those asked for.
type photoEngine struct {
	mu    sync.Mutex
	saved []string // options
	shown atomic.Int32
}

func (e *photoEngine) Lookup(context.Context, string) (*engine.Lookup, error) {
	m := &platform.Media{ID: "7300000000000000001", Platform: "douyin", Title: "Pagi di pasar", Author: "Ibu Sari",
		PageURL: "https://www.douyin.com/note/7300000000000000001",
		Streams: platform.PhotoStreams([]platform.Photo{{URL: "https://p3.example/1.jpg"},
			{URL: "https://p3.example/2.jpg", Clip: "https://v.example/2.mp4"}, {URL: "https://p3.example/3.jpg"}})}
	return &engine.Lookup{Media: m, Options: planner.Options(m)}, nil
}

func (e *photoEngine) Photo(_ context.Context, _ *platform.Media, _ int, accept func([]byte) error) ([]byte, error) {
	defer e.shown.Add(1)
	b := photo(90, 120, 200)
	return b, accept(b)
}

func (e *photoEngine) Run(_ context.Context, job engine.Job, p func(engine.Progress)) (*engine.Result, error) {
	e.mu.Lock()
	e.saved = append(e.saved, job.Option.ID)
	e.mu.Unlock()
	names := []string{"Pagi (1).jpg", "Pagi (2).jpg", "Pagi (2).mp4", "Pagi (3).jpg"}[:len(job.Option.Streams)]
	p(engine.Progress{Stage: engine.StageDownloading, FilesDone: 1, FilesAll: len(names), Done: 900})
	res := &engine.Result{Size: 4000}
	if err := os.MkdirAll(job.Dir, 0o700); err != nil {
		return nil, err
	}
	for _, name := range names {
		path := filepath.Join(job.Dir, name)
		if err := os.WriteFile(path, jpegOf(90, 120), 0o600); err != nil {
			return nil, err
		}
		res.Paths = append(res.Paths, path)
	}
	res.Path = res.Paths[0]
	return res, nil
}

func (e *photoEngine) options() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.saved)
}

const note = "https://www.douyin.com/note/7300000000000000001"

func findPost(t *testing.T, a *app, tt *ui.Tester) {
	t.Helper()
	a.page.Set(pageDownload)
	a.input.Set(note)
	tt.Frame()
	click(t, tt, "Cari")
	until(t, tt, "the post", func() bool { return tt.HasText("Foto × 3 · Klip × 1") })
	tt.Advance(time.Second)
}

// A post of pictures is one download and one entry with several files, all of
// which go to the gallery and the folder chosen.
func TestPostOfPictures(t *testing.T) {
	var mu sync.Mutex
	kept := map[string]string{}
	p := &fakePhone{gallery: func(name, mime string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		kept[name] = mime
		return "Pictures/Keepin", nil
	}}
	e, root := &photoEngine{}, t.TempDir()
	a, tt := startEngine(t, root, e, p)
	a.set(func(s *settings.Settings) { s.Gallery, s.CopyTo = true, "content://folder" })
	findPost(t, a, tt)
	if tt.HasText("Pilih format") {
		t.Error("a post of pictures offers formats")
	}
	click(t, tt, "Unduh foto")
	until(t, tt, "the entry", func() bool { return len(a.listed.Peek()) == 1 })
	r := a.listed.Peek()[0]
	names := []string{"Pagi (1).jpg", "Pagi (2).jpg", "Pagi (2).mp4", "Pagi (3).jpg"}
	if !slices.Equal(r.Names, names) || r.Name != names[0] || r.Format != "JPG × 3 · MP4 × 1" || !r.photo() || len(a.files.Peek()) != 1 {
		t.Fatalf("entry %+v, %d rows of files", r, len(a.files.Peek()))
	}
	until(t, tt, "the copies", func() bool {
		mu.Lock()
		defer mu.Unlock()
		p.mu.Lock()
		defer p.mu.Unlock()
		return len(kept) == 4 && len(p.copied) == 4
	})
	mu.Lock()
	if kept[names[0]] != "image/jpeg" || kept[names[2]] != "video/mp4" {
		t.Errorf("types %v", kept)
	}
	mu.Unlock()

	// Sharing and deleting take all of them; the entry stays.
	shows(tt, pageHistory, a)
	act(t, tt, "Pagi di pasar", "Bagikan")
	until(t, tt, "sharing", func() bool { p.mu.Lock(); defer p.mu.Unlock(); return len(p.shared) == 4 })
	click(t, tt, "Tindakan untuk Pagi di pasar")
	settled(t, tt, "Hapus file")
	if tt.HasText("Putar") || !tt.HasText("Lihat") {
		t.Error("pictures offer to play")
	}
	click(t, tt, "Hapus file")
	settled(t, tt, "Hapus 4 file ini?")
	click(t, tt, "Ya, hapus")
	until(t, tt, "the files gone", func() bool { return len(a.files.Peek()) == 0 })
	if left, _ := os.ReadDir(a.dir); len(left) != 0 || len(a.listed.Peek()) != 1 || a.listed.Peek()[0].Name != "" {
		t.Errorf("%d files left, entries %+v", len(left), a.listed.Peek())
	}
}

func TestChoosePicturesOfAPost(t *testing.T) {
	e := &photoEngine{}
	a, tt := startEngine(t, t.TempDir(), e, &fakePhone{})
	findPost(t, a, tt)
	click(t, tt, "Pilih foto")
	tt.Advance(time.Second)
	until(t, tt, "the pictures", func() bool { _, ok := tt.AccessNamed("Foto live 2"); return ok })
	click(t, tt, "Foto live 2")
	until(t, tt, "two chosen", func() bool { return tt.HasText("2 dari 3 foto dipilih") && tt.HasText("Foto × 2") })
	until(t, tt, "all three loaded", func() bool { return e.shown.Load() == 3 })
	tt.Resize(360, 1100)
	for range 40 { // decoded off the window's thread
		tt.Advance(25 * time.Millisecond)
		time.Sleep(5 * time.Millisecond)
	}
	shoot1(t, tt, "foto-pilih")
	tt.Resize(360, 2400)
	tt.Frame()
	click(t, tt, "Kosongkan")
	if a.download(); len(a.queue.Snapshot()) != 0 {
		t.Fatal("nothing chosen, and yet it downloads")
	}
	if el, ok := tt.AccessNamed("Unduh foto"); !ok || !el.Disabled {
		t.Error("the button stays on with nothing chosen")
	}
	click(t, tt, "Foto 3")
	click(t, tt, "Unduh foto")
	until(t, tt, "the download", func() bool { return slices.Equal(e.options(), []string{"photos-3"}) })
	// The next video has its formats.
	b, bt := start(t, t.TempDir(), &fakeEngine{look: func(context.Context) (*engine.Lookup, error) { return video(), nil }}, &fakePhone{})
	b.input.Set(watch)
	bt.Frame()
	click(t, bt, "Cari")
	until(t, bt, "formats", func() bool { return bt.HasText("Pilih format") && !bt.HasText("Pilih foto") })
}

// post makes a saved post with an entry of its own.
func post(t *testing.T, root string) (dir string, names []string) {
	t.Helper()
	names = []string{"Pasar (1).jpg", "Pasar (2).heic", "Pasar (2).mp4"}
	dir = files(t, root, names...)
	if err := os.WriteFile(filepath.Join(dir, names[0]), photo(900, 1200, 200), 0o600); err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, n := range names {
		paths = append(paths, filepath.Join(dir, n))
	}
	h := history.New(filepath.Join(root, "history.json"), nil)
	if err := h.Load(); err != nil {
		t.Fatal(err)
	}
	if err := h.Add(history.Entry{Key: "abc", Title: "Pasar", Platform: "douyin", Format: history.Types(paths), Path: paths[0],
		Files: names, Ext: ".jpg", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	return dir, names
}

// The pictures show one after another, those Go has no decoder for through
// Android, and the clip plays.
func TestLookThroughAPost(t *testing.T) {
	root := t.TempDir()
	dir, names := post(t, root)
	broken := false
	var mu sync.Mutex
	a, tt := start(t, root, &fakeEngine{}, &fakePhone{draw: func(from, to string) (phone.Picture, error) {
		mu.Lock()
		defer mu.Unlock()
		if broken {
			return phone.Picture{}, errors.New("no decoder")
		}
		return phone.Picture{Made: true, Width: 90, Height: 120}, os.WriteFile(to, jpegOf(90, 120), 0o600)
	}})
	made := playing(a)
	tt.Resize(360, 800)
	shows(tt, pageHistory, a)
	if len(a.listed.Peek()) != 1 || a.listed.Peek()[0].Format != "JPG × 1 · HEIC × 1 · MP4 × 1" {
		t.Fatalf("entries %+v", a.listed.Peek())
	}
	act(t, tt, "Pasar", "Lihat")
	settled(t, tt, "File 1 dari 3")
	pictured := func() bool { _, ok := tt.AccessNamed("Memuat gambar"); return !ok }
	until(t, tt, "the first picture", pictured)
	shoot1(t, tt, "foto-lihat")
	click(t, tt, "Berikutnya")
	until(t, tt, "the second, by Android", func() bool { return tt.HasText("File 2 dari 3") && pictured() })
	if len(*made) != 0 {
		t.Error("a picture went to the player")
	}
	mu.Lock()
	broken = true
	mu.Unlock()
	click(t, tt, "Sebelumnya")
	click(t, tt, "Berikutnya")
	until(t, tt, "why it does not show", func() bool {
		return strings.Contains(strings.Join(tt.Texts(), "\n"), "Gambar ini tidak bisa ditampilkan di sini")
	})
	click(t, tt, "Berikutnya")
	settled(t, tt, "File 3 dari 3")
	click(t, tt, "Putar")
	if len(*made) != 1 || (*made)[0].path != filepath.Join(dir, names[2]) {
		t.Fatalf("players %+v", *made)
	}
}

// One file of a post deleted elsewhere leaves the others; off the history,
// each is a file of its own.
func TestPartsOfAPost(t *testing.T) {
	root := t.TempDir()
	dir, names := post(t, root)
	if err := os.Remove(filepath.Join(dir, names[0])); err != nil {
		t.Fatal(err)
	}
	p := &fakePhone{folder: phone.Folder{URI: "tree", Name: "Foto"}}
	a, _ := start(t, root, &fakeEngine{}, p)
	r := a.listed.Peek()[0]
	if r.Name != names[1] || len(r.Names) != 2 || len(a.files.Peek()) != 1 {
		t.Fatalf("row %+v, %d rows of files", r, len(a.files.Peek()))
	}
	if said := a.saveCopy(r); said != "Salinan tersimpan." || !slices.Equal(p.copied, []string{"tree " + names[1], "tree " + names[2]}) {
		t.Errorf("%q, copied %q", said, p.copied)
	}
	p.folder = phone.Folder{}
	if said := a.saveCopy(r); said != "" || len(p.copied) != 2 {
		t.Errorf("going back copied: %q, %q", said, p.copied)
	}
	a.forget(r)
	if got := a.files.Peek(); len(a.listed.Peek()) != 0 || len(got) != 2 || got[0].Key == got[1].Key {
		t.Errorf("rows of files %+v", got)
	}
}

// With the history off the queue still shows every file of the post, and says
// so once they are gone.
func TestPostWithoutAnEntry(t *testing.T) {
	a, tt := startEngine(t, t.TempDir(), &photoEngine{}, &fakePhone{})
	off := false
	a.set(func(s *settings.Settings) { s.History = &off })
	findPost(t, a, tt)
	click(t, tt, "Unduh foto")
	until(t, tt, "the files", func() bool { return len(a.files.Peek()) == 4 })
	j := a.queue.Snapshot()[0]
	if r := a.saved(j); len(a.listed.Peek()) != 0 || len(r.Names) != 4 || r.Name != "Pagi (1).jpg" || r.Format != "JPG × 3 · MP4 × 1" {
		t.Fatalf("row %+v", r)
	}
	if err := os.Remove(filepath.Join(a.dir, "Pagi (1).jpg")); err != nil {
		t.Fatal(err)
	}
	a.refresh()
	if r := a.saved(j); r.Name != "Pagi (2).jpg" || len(r.Names) != 3 {
		t.Errorf("row %+v", r)
	}
	if err := a.removeAll(a.saved(j)); err != nil {
		t.Fatal(err)
	}
	a.refresh()
	a.playHere(a.saved(j))
	settled(t, tt, "File ini sudah tidak ada di Keepin.")
}

// The names claimed for a post that was being finished stay reserved.
func TestSweepKeepsTheNamesOfAPost(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"a (1).jpg", "a (2).jpg", "stale.jpg"} {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sweep(dir, jobs.Saved{Jobs: []jobs.Record{{Key: "ab", Resume: &engine.Checkpoint{Files: []engine.File{
		{Final: filepath.Join(dir, "a (1).jpg")}, {Final: filepath.Join(dir, "a (2).jpg")}, {}}}}}})
	left, _ := os.ReadDir(dir)
	if len(left) != 2 {
		t.Errorf("%d files left", len(left))
	}
}

func TestPhotoTexts(t *testing.T) {
	m := &platform.Media{Streams: platform.PhotoStreams([]platform.Photo{{URL: "https://p3.example/1.jpg"}, {URL: "https://p3.example/2.jpg"}})}
	j := jobs.Job{State: jobs.Downloading, Platform: "rednote", HasOption: true, Option: planner.Options(m)[0], FilesDone: 1, FilesAll: 2, Done: 5000, ETA: -1}
	if got := about(j); got != "RedNote · Foto × 2" {
		t.Errorf("about %q", got)
	}
	if b, _ := figures(j); b != "5 KB · 1 dari 2 file" || !moved(j) || percent(j) != "50%" {
		t.Errorf("figures %q, %s", b, percent(j))
	}
	if got := progressText(j); !strings.HasSuffix(got, "1 dari 2 file") {
		t.Errorf("progress %q", got)
	}
	j.State = jobs.Paused
	if got := jobText(j); got != "Dijeda · 1 dari 2 file tersimpan" {
		t.Errorf("paused %q", got)
	}
}

// Flipping quickly through a post of large pictures has one of them in memory
// at a time, and none of those passed by.
func TestLookReadsOnePictureAtATime(t *testing.T) {
	root := t.TempDir()
	var names, paths []string
	for i := range 35 {
		names = append(names, fmt.Sprintf("Pasar (%d).heic", i+1)) // read by Android
	}
	dir := files(t, root, names...)
	for _, n := range names {
		paths = append(paths, filepath.Join(dir, n))
	}
	h := history.New(filepath.Join(root, "history.json"), nil)
	if err := h.Load(); err != nil {
		t.Fatal(err)
	}
	if err := h.Add(history.Entry{Key: "abc", Title: "Pasar", Platform: "douyin", Format: history.Types(paths), Path: paths[0],
		Files: names, Ext: ".heic", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	at, most, drawn := 0, 0, 0
	hold := make(chan struct{})
	a, tt := start(t, root, &fakeEngine{}, &fakePhone{draw: func(from, to string) (phone.Picture, error) {
		if !strings.HasPrefix(filepath.Base(from), "in-") {
			return phone.Picture{}, errors.New("no picture of the row")
		}
		mu.Lock()
		drawn++
		at++
		most = max(most, at)
		mu.Unlock()
		<-hold
		mu.Lock()
		at--
		mu.Unlock()
		return phone.Picture{Made: true, Width: 90, Height: 120}, os.WriteFile(to, jpegOf(90, 120), 0o600)
	}})
	tt.Resize(360, 800)
	shows(tt, pageHistory, a)
	act(t, tt, "Pasar", "Lihat")
	settled(t, tt, "File 1 dari 35")
	until(t, tt, "the first being read", func() bool { mu.Lock(); defer mu.Unlock(); return drawn == 1 })
	for i := 2; i <= 35; i++ {
		click(t, tt, "Berikutnya")
		tt.Frame()
	}
	if !tt.HasText("File 35 dari 35") {
		t.Fatal("not at the last picture")
	}
	time.Sleep(50 * time.Millisecond)
	close(hold)
	until(t, tt, "the last picture", func() bool { _, ok := tt.AccessNamed("Memuat gambar"); return !ok })
	mu.Lock()
	defer mu.Unlock()
	if most != 1 || drawn != 2 {
		t.Errorf("%d pictures at once, %d read", most, drawn)
	}
}
