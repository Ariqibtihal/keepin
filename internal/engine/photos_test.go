package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"keepin.my.id/desktop/internal/apperr"
	"keepin.my.id/desktop/internal/link"
	"keepin.my.id/desktop/internal/media/mp4check"
	"keepin.my.id/desktop/internal/media/piccheck/pictest"
	"keepin.my.id/desktop/internal/planner"
	"keepin.my.id/desktop/internal/platform"
)

// album serves a post of four pictures, each of another type, the second a
// live photo, and reads it as a platform's reader does.
type album struct {
	*httptest.Server
	mu    sync.Mutex
	files map[string][]byte
	asked []string
	// hook, when set, answers a request itself.
	hook func(w http.ResponseWriter, r *http.Request) bool
	read int
	last int // the last picture's number
}

func newAlbum(t *testing.T) (*album, *Engine) {
	t.Helper()
	a := &album{last: 4, files: map[string][]byte{
		"1.webp": pictest.JPEG(300, 400), // named another type than it is
		"2.jpeg": pictest.WebP(1080, 1440),
		"2.mp4":  progressive(t, sound, picture), // the site's order of tracks
		"3.jpeg": pictest.HEIC(720, 960),
		"4.jpeg": pictest.PNG(30, 40),
	}}
	a.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		a.mu.Lock()
		a.asked = append(a.asked, name)
		b, hook := a.files[name], a.hook
		a.mu.Unlock()
		if hook != nil && hook(w, r) {
			return
		}
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader(string(b)))
	}))
	t.Cleanup(a.Close)
	e := New(portableStorage{})
	e.Downloader.HTTP = a.Client()
	e.Downloader.Backoff = nil
	e.Readers = map[link.Platform]Reader{link.Douyin: a}
	return a, e
}

func (a *album) Fetch(_ context.Context, l link.Link) (*platform.Media, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.read++
	at := func(name string) string { return fmt.Sprintf("%s/%s?sig=%d", a.URL, name, a.read) }
	list := []platform.Photo{{URL: at("1.webp")}, {URL: at("2.jpeg"), Clip: at("2.mp4")}, {URL: at("3.jpeg")}, {URL: at("4.jpeg")}}[:a.last]
	return &platform.Media{Platform: string(l.Platform), ID: l.ID, PageURL: l.URL, Title: "Liburan: hari 1", Streams: platform.PhotoStreams(list)}, nil
}

func (a *album) requests() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := slices.Clone(a.asked)
	a.asked = nil
	slices.Sort(out)
	return out
}

func (a *album) answer(hook func(w http.ResponseWriter, r *http.Request) bool) {
	a.mu.Lock()
	a.hook = hook
	a.mu.Unlock()
}

func albumJob(t *testing.T, e *Engine, dir string, numbers ...int) Job {
	t.Helper()
	lk, err := e.Lookup(context.Background(), "https://www.douyin.com/note/6961737553342991651")
	if err != nil {
		t.Fatal(err)
	}
	opt, err := planner.Choose(lk.Options, planner.Auto)
	if err != nil {
		t.Fatal(err)
	}
	if numbers != nil {
		opt, _ = opt.Pick(numbers)
	}
	return Job{Media: lk.Media, Option: opt, Dir: dir, Key: "a1b2"}
}

var albumFiles = []string{"Liburan- hari 1 (1).jpg", "Liburan- hari 1 (2).mp4", "Liburan- hari 1 (2).webp", "Liburan- hari 1 (3).heic", "Liburan- hari 1 (4).png"}

func TestPostOfPicturesIsSaved(t *testing.T) {
	a, e := newAlbum(t)
	dir := t.TempDir()
	var last Progress
	var stages []Stage
	res, err := e.Run(context.Background(), albumJob(t, e, dir), inTurn(func(p Progress) {
		if p.Stage == StageDownloading {
			last = p
		}
		if len(stages) == 0 || stages[len(stages)-1] != p.Stage {
			stages = append(stages, p.Stage)
		}
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got := names(t, dir); !slices.Equal(got, albumFiles) {
		t.Fatalf("files %q", got)
	}
	// In the post's order, a clip after its picture.
	var order []string
	var size int64
	for _, p := range res.Paths {
		order = append(order, strings.TrimPrefix(filepath.Base(p), "Liburan- hari 1 "))
		st, _ := os.Stat(p)
		size += st.Size()
	}
	if !slices.Equal(order, []string{"(1).jpg", "(2).webp", "(2).mp4", "(3).heic", "(4).png"}) || res.Path != res.Paths[0] || res.Size != size {
		t.Errorf("result %+v", res)
	}
	// The site's own bytes, and a clip as every MP4 of Keepin.
	if b, _ := os.ReadFile(res.Paths[0]); string(b) != string(a.files["1.webp"]) {
		t.Error("the picture was changed")
	}
	if r, err := mp4check.File(res.Paths[2], mp4check.Expect{Video: true, Audio: true}); err != nil || !r.FastStart {
		t.Errorf("clip: %v", err)
	}
	if last.FilesDone != 5 || last.FilesAll != 5 || last.Total != 0 || last.Done != res.Downloaded {
		t.Errorf("last progress %+v of %d", last, res.Downloaded)
	}
	if !slices.Equal(stages, []Stage{StageDownloading, StageVerifying, StageFinalizing}) {
		t.Errorf("stages %v", stages)
	}
	if got := a.requests(); len(got) != 5 {
		t.Errorf("asked %v", got)
	}
}

// Only the pictures chosen are asked for, and keep their numbers; a second
// time they get other names, and nothing is replaced.
func TestSomePictures(t *testing.T) {
	a, e := newAlbum(t)
	dir := t.TempDir()
	for range 2 {
		if _, err := e.Run(context.Background(), albumJob(t, e, dir, 4, 2), nil); err != nil {
			t.Fatal(err)
		}
		if got := a.requests(); !slices.Equal(got, []string{"2.jpeg", "2.mp4", "4.jpeg"}) {
			t.Errorf("asked %v", got)
		}
	}
	want := []string{"Liburan- hari 1 (2) (2).mp4", "Liburan- hari 1 (2) (2).webp", "Liburan- hari 1 (2).mp4", "Liburan- hari 1 (2).webp", "Liburan- hari 1 (4) (2).png", "Liburan- hari 1 (4).png"}
	if got := names(t, dir); !slices.Equal(got, want) {
		t.Errorf("files %q", got)
	}
}

// A post of one picture needs no number.
func TestOnePicture(t *testing.T) {
	a, e := newAlbum(t)
	a.last = 1
	dir := t.TempDir()
	res, err := e.Run(context.Background(), albumJob(t, e, dir), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(t, dir); !slices.Equal(got, []string{"Liburan- hari 1.jpg"}) || len(res.Paths) != 1 {
		t.Errorf("files %q, %+v", got, res)
	}
}

// What is no whole picture is not saved, nor is the rest of the post.
func TestDamagedPictureFailsThePost(t *testing.T) {
	for name, b := range map[string][]byte{
		"a page": []byte("<html>" + strings.Repeat("x", 500)), "cut": pictest.PNG(30, 40)[:60], "a clip as picture": progressive(t, picture),
	} {
		a, e := newAlbum(t)
		a.files["3.jpeg"] = b
		dir := t.TempDir()
		if _, err := e.Run(context.Background(), albumJob(t, e, dir), nil); !apperr.Is(err, apperr.MediaInvalid) {
			t.Errorf("%s: %v", name, err)
		}
		if got := names(t, dir); len(got) != 0 {
			t.Errorf("%s left %v", name, got)
		}
	}
	a, e := newAlbum(t)
	a.files["2.mp4"] = a.files["1.webp"]
	if _, err := e.Run(context.Background(), albumJob(t, e, t.TempDir()), nil); !apperr.Is(err, apperr.MediaInvalid) {
		t.Errorf("a picture as clip: %v", err)
	}
}

// A stopped post keeps its whole pictures, and asks for the others only. The
// post was read again meanwhile, so every address is another.
func TestStoppedPostGoesOn(t *testing.T) {
	a, e := newAlbum(t)
	dir := t.TempDir()
	job := albumJob(t, e, dir)
	var sv saves
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	job.Saved = sv.add
	a.answer(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/4.jpeg" {
			return false
		}
		// Half of the last picture, once the others are there.
		b := a.files["4.jpeg"]
		w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", len(b)-1, len(b)))
		w.Header().Set("Content-Length", fmt.Sprint(len(b)))
		w.WriteHeader(http.StatusPartialContent)
		w.Write(b[:len(b)/2])
		w.(http.Flusher).Flush()
		for i := 0; i < 500; i++ {
			done := 0
			for _, tr := range sv.get().Tracks {
				if tr.Stored > 0 {
					done++
				}
			}
			if done == 4 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel(ErrStopped)
		<-r.Context().Done()
		return true
	})
	if _, err := e.Run(ctx, job, nil); err == nil {
		t.Fatal("the run was not stopped")
	}
	cp := sv.get()
	if len(cp.Tracks) != 5 || cp.Tracks[4].Stored != 0 || cp.Tracks[0].Stored != int64(len(a.files["1.webp"])) {
		t.Fatalf("resume point %+v", cp)
	}
	if got := names(t, dir); len(got) != 1 || got[0] != ".keepin-a1b2" {
		t.Fatalf("files %v", got)
	}
	a.answer(nil)
	a.requests()
	again := albumJob(t, e, dir)
	again.Resume = &cp
	var first Progress
	if _, err := e.Run(context.Background(), again, inTurn(func(p Progress) {
		if first.Stage == "" {
			first = p
		}
	})); err != nil {
		t.Fatal(err)
	}
	if got := a.requests(); !slices.Equal(got, []string{"4.jpeg"}) || first.FilesDone != 4 {
		t.Errorf("asked %v, first progress %+v", got, first)
	}
	if got := names(t, dir); !slices.Equal(got, albumFiles) {
		t.Errorf("files %q", got)
	}
	// Bytes saved of another picture are not taken for this one.
	other := albumJob(t, e, t.TempDir())
	cp.Tracks[0].Identity = "0000"
	os.Mkdir(WorkDir(other.Dir, other.Key), 0o755)
	other.Resume = &cp
	if _, err := e.Run(context.Background(), other, nil); !apperr.Is(err, apperr.RestartNeeded) {
		t.Errorf("another picture: %v", err)
	}
}

// Addresses that expired are renewed by one reading for the whole post, and
// one refused again ends the job.
func TestPicturesAreRenewedOnce(t *testing.T) {
	a, e := newAlbum(t)
	job := albumJob(t, e, t.TempDir())
	renewed := 0
	job.Renewed = func(*platform.Media) { renewed++ }
	a.answer(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Query().Get("sig") == "2" {
			return false
		}
		w.WriteHeader(http.StatusForbidden)
		return true
	})
	if _, err := e.Run(context.Background(), job, nil); err != nil || a.read != 2 || renewed != 1 {
		t.Fatalf("%v after %d readings", err, a.read)
	}
	a.answer(func(w http.ResponseWriter, r *http.Request) bool { w.WriteHeader(http.StatusForbidden); return true })
	if _, err := e.Run(context.Background(), albumJob(t, e, t.TempDir()), nil); !apperr.Is(err, apperr.SourceRefused) {
		t.Errorf("refused again: %v", err)
	}
}

// heldAlbum lets the first moves through and fails the later ones.
type heldAlbum struct {
	portableStorage
	moves int
}

func (h *heldAlbum) Move(src, dst string) error {
	if h.moves--; h.moves < 0 {
		return errors.New("being used by another process")
	}
	return h.portableStorage.Move(src, dst)
}

// A job cut off while its files move is settled without a second copy of
// those already moved, by the next run as by the next start.
func TestPicturesMovedInPart(t *testing.T) {
	waits := heldWaits
	heldWaits = nil
	defer func() { heldWaits = waits }()
	for name, finish := range map[string]func(e *Engine, job Job, cp Checkpoint) (*Result, error){
		"run":    func(e *Engine, job Job, cp Checkpoint) (*Result, error) { return e.Run(context.Background(), job, nil) },
		"settle": func(e *Engine, job Job, cp Checkpoint) (*Result, error) { return e.Settle(job.Dir, job.Key, cp) },
	} {
		a, e := newAlbum(t)
		h := &heldAlbum{moves: 2}
		e.Storage = h
		dir := t.TempDir()
		job := albumJob(t, e, dir)
		var sv saves
		job.Saved = sv.add
		if _, err := e.Run(context.Background(), job, nil); !apperr.Is(err, apperr.FolderDenied) {
			t.Fatal(name, err)
		}
		cp := sv.get()
		if len(cp.Files) != 5 || cp.Out != cp.Files[0].Out || cp.Final != cp.Files[0].Final || cp.Files[4].Final == "" {
			t.Fatalf("%s: resume point %+v", name, cp)
		}
		if got := names(t, dir); len(got) != 3 { // two pictures and the job folder
			t.Fatalf("%s: files %q", name, got)
		}
		// The name of the clip was taken meanwhile.
		os.WriteFile(filepath.Join(dir, "Liburan- hari 1 (2).mp4"), []byte("mine"), 0o600)
		a.requests()
		h.moves = 100
		job.Resume = &cp
		res, err := finish(e, job, cp)
		if err != nil {
			t.Fatal(name, err)
		}
		want := slices.Insert(slices.Clone(albumFiles), 1, "Liburan- hari 1 (2) (2).mp4")
		if got := names(t, dir); !slices.Equal(got, want) || len(res.Paths) != 5 || filepath.Base(res.Paths[2]) != "Liburan- hari 1 (2) (2).mp4" {
			t.Errorf("%s: files %q, result %+v", name, got, res)
		}
		if b, _ := os.ReadFile(filepath.Join(dir, "Liburan- hari 1 (2).mp4")); string(b) != "mine" {
			t.Errorf("%s: a file Keepin does not own was replaced", name)
		}
		if got := a.requests(); len(got) != 0 {
			t.Errorf("%s asked %v", name, got)
		}
	}
}

// A picture gone while finalizing is asked about, and the empty names go
// with the job.
func TestPicturesGoneWhileFinalizing(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(WorkDir(dir, "a1b2"), 0o755)
	os.WriteFile(filepath.Join(WorkDir(dir, "a1b2"), "src0.picture"), []byte("abc"), 0o600)
	cp := Checkpoint{OptionID: "photos", Out: "src0.picture", Final: filepath.Join(dir, "A (1).jpg"), Size: 3, Files: []File{
		{Out: "src0.picture", Final: filepath.Join(dir, "A (1).jpg"), Size: 3, Name: " (1).jpg"},
		{Out: "src1.picture", Final: filepath.Join(dir, "A (2).jpg"), Size: 3, Name: " (2).jpg"}}}
	for _, f := range cp.Files {
		os.WriteFile(f.Final, nil, 0o600)
	}
	if _, err := New(portableStorage{}).Settle(dir, "a1b2", cp); !apperr.Is(err, apperr.RestartNeeded) {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "A (2).jpg"), []byte("the user's"), 0o600)
	Release(dir, cp)
	if got := names(t, dir); !slices.Equal(got, []string{".keepin-a1b2", "A (2).jpg"}) {
		t.Errorf("files %q", got)
	}
}

// A picture that had to take another name goes back when a later one cannot
// move: the resume point does not know that name, and the picture would be
// lost to the job and left behind.
func TestSettleFailsWithoutStrayPictures(t *testing.T) {
	waits := heldWaits
	heldWaits = nil
	defer func() { heldWaits = waits }()
	_, e := newAlbum(t)
	h := &heldAlbum{}
	e.Storage = h
	dir := t.TempDir()
	job := albumJob(t, e, dir)
	var sv saves
	job.Saved = sv.add
	if _, err := e.Run(context.Background(), job, nil); !apperr.Is(err, apperr.FolderDenied) {
		t.Fatal(err)
	}
	cp := sv.get()
	os.WriteFile(cp.Files[0].Final, []byte("mine"), 0o600)
	for _, f := range cp.Files[1:] {
		os.WriteFile(f.Final, nil, 0o600)
	}
	e.Storage = &pickyStorage{refuse: "(2).webp"}
	if _, err := e.Settle(dir, job.Key, cp); !apperr.Is(err, apperr.FolderDenied) {
		t.Fatal(err)
	}
	e.Storage = portableStorage{}
	job.Resume = &cp
	res, err := e.Run(context.Background(), job, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(t, dir); len(got) != 6 || filepath.Base(res.Path) != "Liburan- hari 1 (1) (2).jpg" {
		t.Errorf("files %q", got)
	}
}

// pickyStorage moves nothing to a name with that end.
type pickyStorage struct {
	portableStorage
	refuse string
}

func (p *pickyStorage) Move(src, dst string) error {
	if strings.HasSuffix(dst, p.refuse) {
		return errors.New("being used by another process")
	}
	return p.portableStorage.Move(src, dst)
}
