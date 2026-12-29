package engine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"keepin.my.id/desktop/internal/apperr"
	"keepin.my.id/desktop/internal/fsutil"
	"keepin.my.id/desktop/internal/media/mp4check"
	"keepin.my.id/desktop/internal/media/mp4mux"
	"keepin.my.id/desktop/internal/media/piccheck"
	"keepin.my.id/desktop/internal/platform"
	"keepin.my.id/desktop/internal/transfer"
)

// A post of pictures is one job with several files. Each picture is saved as
// the site gives it, under the type its content has, and a live photo's clip
// beside it. The files get their names together, once all are whole. A
// picture is small: one cut off starts over, those complete stay.

// photosAtOnce is how many of a post's files are transferred side by side.
const photosAtOnce = 3

// File is one file of a post of pictures while the job is finalizing.
type File struct {
	// Out is the verified file in the job folder, Final the name claimed for
	// it and Size its size, as in Checkpoint.
	Out   string `json:"out"`
	Final string `json:"final,omitempty"`
	Size  int64  `json:"size"`
	// Name is what follows the post's title in its name: " (3).jpg".
	Name string `json:"name"`
}

// runPhotos downloads, checks and names the pictures of the job's option.
func (e *Engine) runPhotos(ctx context.Context, job Job, work string, resume *Checkpoint, cp *checkpoints, rep *reporter) (*Result, error) {
	res := &Result{}
	paths, err := e.fetchPhotos(ctx, job, work, resume, cp, rep, res)
	if err != nil {
		return nil, err
	}
	rep.stage(StageVerifying, 0, 0)
	numbered := job.Media.Photos() > 1
	files := make([]File, len(paths))
	for i, s := range job.Option.Streams {
		if files[i], err = e.checkPhoto(ctx, s, paths[i], numbered); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rep.stage(StageFinalizing, 0, 0)
	return res, e.namePhotos(ctx, job, work, files, cp, res)
}

// fetchPhotos downloads the option's files into work, those a run before
// completed left as they are, and returns their paths.
func (e *Engine) fetchPhotos(ctx context.Context, job Job, work string, resume *Checkpoint, cp *checkpoints, rep *reporter, res *Result) ([]string, error) {
	streams := job.Option.Streams
	tracks, err := resumeTracks(job, work, resume)
	if err != nil {
		return nil, err
	}
	cp.set(func(c *Checkpoint) { c.OptionID, c.Tracks = job.Option.ID, tracks })
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		mu       sync.Mutex // res and complete
		wg       sync.WaitGroup
		complete int
		paths    = make([]string, len(streams))
		errs     = make([]error, len(streams))
		turn     = make(chan struct{}, photosAtOnce)
		renew    = e.renewer(job.Media, job.Renewed)
	)
	for _, t := range tracks {
		res.Downloaded += t.Stored
		if t.Stored > 0 {
			complete++
		}
	}
	rep.count(complete, len(streams))
	rep.stage(StageDownloading, res.Downloaded, job.Option.Size)
	for i, s := range streams {
		paths[i] = filepath.Join(work, tracks[i].File)
		if tracks[i].Stored > 0 {
			continue // complete already
		}
		wg.Go(func() {
			select {
			case turn <- struct{}{}:
				defer func() { <-turn }()
			case <-ctx.Done():
				errs[i] = ctx.Err()
				return
			}
			n, err := e.fetchPhoto(ctx, s, paths[i], func(k int64) {
				mu.Lock()
				res.Downloaded += k
				done := res.Downloaded
				mu.Unlock()
				rep.update(StageDownloading, done, job.Option.Size)
			}, func(ctx context.Context) (transfer.Source, error) {
				mu.Lock()
				res.Refreshes++
				mu.Unlock()
				return renew(ctx, s, s.URL)
			})
			if err != nil {
				errs[i] = err
				cancel() // a post is whole or not saved
				return
			}
			cp.set(func(c *Checkpoint) { c.Tracks[i].Stored, c.Tracks[i].Total = n, n })
			mu.Lock()
			complete++
			rep.count(complete, len(streams))
			done := res.Downloaded
			mu.Unlock()
			rep.update(StageDownloading, done, job.Option.Size)
		})
	}
	wg.Wait()
	if err := firstError(errs); err != nil {
		return nil, err
	}
	rep.flush(StageDownloading, res.Downloaded, job.Option.Size)
	return paths, nil
}

// fetchPhoto downloads one file whole and returns its size.
func (e *Engine) fetchPhoto(ctx context.Context, s platform.Stream, path string, moved func(int64), renew transfer.Refresh) (int64, error) {
	f, err := openTrack(path, 0)
	if err != nil {
		return 0, err
	}
	src := transfer.Source{URL: s.URL, Header: s.Header, Size: s.Size, Identity: s.Identity, DialNetwork: s.DialNetwork}
	n, err := e.Downloader.Fetch(ctx, src, f, 0, moved, renew)
	if cerr := f.Close(); err == nil && cerr != nil {
		err = transfer.WriteError(cerr)
	}
	return n, err
}

// checkPhoto verifies a downloaded file and tells what its name ends with. A
// clip is written anew, as every MP4 Keepin saves.
func (e *Engine) checkPhoto(ctx context.Context, s platform.Stream, path string, numbered bool) (File, error) {
	ext := ".mp4"
	if s.Container == platform.Picture {
		info, err := piccheck.File(path)
		switch {
		case errors.Is(err, piccheck.ErrInvalid):
			return File{}, apperr.Wrap(apperr.MediaInvalid, err, "picture check")
		case err != nil:
			return File{}, err
		}
		ext = info.Ext
	} else {
		out := filepath.Join(filepath.Dir(path), fmt.Sprintf("clip%d.mp4", s.Photo))
		if err := e.writeClip(ctx, path, out); err != nil {
			return File{}, err
		}
		path = out
	}
	st, err := os.Stat(path)
	if err != nil {
		return File{}, err
	}
	name := ext
	if numbered {
		name = fmt.Sprintf(" (%d)%s", s.Photo, ext)
	}
	return File{Out: filepath.Base(path), Size: st.Size(), Name: name}, nil
}

// writeClip joins the tracks of a live photo's clip into out and checks them.
func (e *Engine) writeClip(ctx context.Context, in, out string) error {
	info, err := probeFile(in)
	if err != nil {
		return apperr.Wrap(apperr.MediaInvalid, err, "reading a clip")
	}
	if info.Video == nil {
		return apperr.New(apperr.MediaInvalid, "a clip without a picture")
	}
	if err := fresh(ctx, out); err != nil {
		return err
	}
	want := mp4check.Expect{Video: true, Audio: info.Audio != nil, VideoDuration: info.Video.Duration}
	if want.Audio {
		want.AudioDuration = info.Audio.Duration
	}
	if _, err := mp4mux.Mux(ctx, []string{in}, out, mp4mux.Options{Now: e.Now, Video: true, Audio: want.Audio}); err != nil {
		return muxError(ctx, err)
	}
	if _, err := mp4check.File(out, want); err != nil {
		return apperr.Wrap(apperr.MediaInvalid, err, "clip check")
	}
	return nil
}

// namePhotos gives the verified files their names in the destination: all
// names are claimed and saved first, then each file moves, as name does for
// one. Files that have theirs since an earlier try keep it.
func (e *Engine) namePhotos(ctx context.Context, job Job, work string, files []File, cp *checkpoints, res *Result) error {
	base := fsutil.SafeName(job.Media.Title, job.Media.Platform+"-"+job.Media.ID)
	moved := make([]bool, len(files))
	for i := range files {
		f := &files[i]
		if moved[i] = f.placed(work); moved[i] || emptyFile(f.Final) {
			continue
		}
		f.Final = ""
		stem := strings.TrimSuffix(f.Name, filepath.Ext(f.Name))
		final, err := e.Storage.Claim(job.Dir, base+stem, filepath.Ext(f.Name))
		if err != nil {
			cp.photos(files)
			return apperr.Wrap(apperr.FolderDenied, err, "naming the pictures")
		}
		f.Final = final
	}
	cp.photos(files)
	for i, f := range files {
		if moved[i] {
			continue
		}
		if err := e.move(ctx, filepath.Join(work, f.Out), f.Final); err != nil {
			for k := i; k < len(files); k++ {
				if !moved[k] && emptyFile(files[k].Final) {
					os.Remove(files[k].Final)
				}
			}
			return apperr.Wrap(apperr.FolderDenied, err, "moving the pictures into place")
		}
	}
	res.photos(files)
	return nil
}

// placed reports a file that moved out of the job folder work into its name.
func (f *File) placed(work string) bool {
	if _, err := os.Lstat(filepath.Join(work, f.Out)); f.Final == "" || !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	st, err := os.Stat(f.Final)
	return err == nil && st.Mode().IsRegular() && st.Size() == f.Size
}

func (r *Result) photos(files []File) {
	for _, f := range files {
		r.Paths = append(r.Paths, f.Final)
		r.Size += f.Size
	}
	r.Path = r.Paths[0]
}

// photos saves where the post's files stand. The first stands for the job
// where one is asked for.
func (c *checkpoints) photos(files []File) {
	c.set(func(cp *Checkpoint) {
		cp.Files = append([]File(nil), files...)
		cp.Out, cp.Final, cp.Size = files[0].Out, files[0].Final, files[0].Size
	})
}

// finishedPhotos makes sure that each file of cp has its name or is in the
// job folder, and fails as finished does.
func finishedPhotos(dir, key string, cp Checkpoint) error {
	if len(cp.Files) == 0 {
		return apperr.New(apperr.RestartNeeded, "no pictures to move into place")
	}
	for _, f := range cp.Files {
		if _, err := finished(dir, key, Checkpoint{Out: f.Out, Final: f.Final, Size: f.Size}); err != nil {
			return err
		}
	}
	return nil
}

// placePhotos is place for a post of pictures.
func (e *Engine) placePhotos(ctx context.Context, job Job, rep *reporter) (*Result, error) {
	r := job.Resume
	if err := finishedPhotos(job.Dir, job.Key, *r); err != nil {
		return nil, err
	}
	rep.stage(StageFinalizing, 0, 0)
	res := &Result{}
	for _, t := range r.Tracks {
		res.Downloaded += t.Stored
	}
	files := append([]File(nil), r.Files...)
	if err := e.namePhotos(ctx, job, WorkDir(job.Dir, job.Key), files, &checkpoints{cp: *r, saved: job.Saved}, res); err != nil {
		return nil, err
	}
	Discard(job.Dir, job.Key)
	return res, nil
}

// settlePhotos is Settle for a post of pictures: those already moved stay,
// and the others move now.
func (e *Engine) settlePhotos(dir, key string, cp Checkpoint) (*Result, error) {
	if err := finishedPhotos(dir, key, cp); err != nil {
		return nil, err
	}
	work, files := WorkDir(dir, key), append([]File(nil), cp.Files...)
	// Those moved under a name cp does not have go back when a later one
	// fails: a next try, which goes on with cp, would not find them.
	var back []func()
	fail := func(err error) (*Result, error) {
		for _, undo := range back {
			undo()
		}
		return nil, err
	}
	for i := range files {
		f := &files[i]
		if f.Final == "" {
			return fail(apperr.New(apperr.FolderDenied, "a picture has no name yet")) // placePhotos gives it one
		}
		if f.placed(work) {
			continue
		}
		out := filepath.Join(work, f.Out)
		final, err := e.settle(dir, out, f.Final)
		if err != nil {
			return fail(err)
		}
		if final != f.Final {
			f.Final = final
			back = append(back, func() { _ = e.Storage.Move(final, out) })
		}
	}
	Discard(dir, key)
	res := &Result{}
	res.photos(files)
	return res, nil
}
