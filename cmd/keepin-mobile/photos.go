package main

import (
	"context"
	"errors"
	"image"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"keepin.my.id/desktop/internal/history"
	"keepin.my.id/desktop/internal/hostfs"
	"keepin.my.id/desktop/internal/i18n"
	"keepin.my.id/desktop/internal/jobs"
	"keepin.my.id/desktop/internal/media/piccheck"
	pics "keepin.my.id/desktop/internal/pictures"
	"keepin.my.id/desktop/internal/planner"
	kui "keepin.my.id/desktop/internal/ui"
)

// A post of pictures: choosing among them before the download, and its row,
// which stands for several files.

// names are the files of r that are still there.
func (r row) names() []string {
	if len(r.Names) > 0 {
		return r.Names
	}
	if r.Name != "" {
		return []string{r.Name}
	}
	return nil
}

// photo reports a post of pictures, or a picture of its own.
func (r row) photo() bool { return len(r.Files) > 0 || piccheck.Named(r.Path) }

// one is r with the file of that name alone.
func (r row) one(name string) row {
	r.Name, r.Names, r.Files = name, nil, nil
	r.Path = filepath.Join(filepath.Dir(r.Path), name)
	r.Ext = strings.ToLower(filepath.Ext(name))
	r.Format, r.Size = history.Types([]string{name}), 0 // those told are the whole post's
	return r
}

// each calls fn for every file of r, also after one fails.
func (a *app) each(r row, fn func(path, name string) error) error {
	var errs []error
	for _, name := range r.names() {
		errs = append(errs, fn(filepath.Join(a.dir, name), name))
	}
	return errors.Join(errs...)
}

// copyAll saves copies of a post's files in a folder the user picks: Android
// asks for a name and a place of each file otherwise.
func (a *app) copyAll(r row) string {
	ctx := context.Background()
	folder, err := a.phone.PickFolder(ctx)
	if err == nil && folder.URI == "" {
		return "" // the user went back
	}
	if err == nil {
		err = a.each(r, func(path, name string) error { return a.phone.CopyTo(ctx, folder.URI, path, name, mimeOf(name)) })
	}
	if err != nil {
		log.Printf("keepin: copies: %v", err)
		return tr("Salinan gagal disimpan.", "The copy could not be saved.")
	}
	return tr("Salinan tersimpan.", "Copy saved.")
}

// removeAll deletes the files of r. One that is gone already is no failure.
func (a *app) removeAll(r row) error {
	return a.each(r, func(path, _ string) error {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	})
}

// removeWords ask before the files of r are deleted.
func removeWords(r row) (head, stays string) {
	switch n := len(r.names()); {
	case n > 1:
		return trf("Hapus %d file ini?", "Delete these %d files?", n),
			tr("Semua file postingan ini akan dihapus permanen dari Keepin dan tidak bisa dikembalikan. Salinan di galeri tetap ada.",
				"All files of this post are deleted from Keepin for good. Copies in the gallery stay.")
	case r.audio():
		return tr("Hapus file ini?", "Delete this file?"),
			tr("File akan dihapus permanen dari Keepin dan tidak bisa dikembalikan. Salinan di Musik tetap ada.", "The file is deleted from Keepin for good. Copies in Music stay.")
	}
	return tr("Hapus file ini?", "Delete this file?"),
		tr("File akan dihapus permanen dari Keepin dan tidak bisa dikembalikan. Salinan di galeri tetap ada.", "The file is deleted from Keepin for good. Copies in the gallery stay.")
}

// chosen is the option to download, false with every picture left out.
func (a *app) chosen(opts []planner.Option) (planner.Option, bool) {
	if a.photos.Get() != nil {
		return planner.Find(opts, a.photoPick.Get())
	}
	if i := a.selected.Get(); i >= 0 && i < len(opts) {
		return opts[i], true
	}
	return planner.Option{}, false
}

// photoChoice shows what is saved of the post found, and its pictures once
// the user wants to choose.
func (a *app) photoChoice(p *kui.Photos, opts []planner.Option) {
	ui.OnCleanup(p.Close)
	word := func(key string) string { return i18n.T(lang(), key) }
	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		ui.Text(func() string {
			if opt, ok := a.chosen(opts); ok {
				return optionLine(opt)
			}
			return word("photos.pick")
		}).Style(font(14), s.FontWeight(s.Semibold)).Role(ui.RoleHeading).Level(2)
		ui.Text(word("photos.note")).Style(mutedText())
		if !p.Many() {
			return
		}
		button("secondary", iconGallery, word("photos.choose"), func() { p.Open.Set(!p.Open.Peek()) }).Expanded(p.Open.Get).Style(s.Width(s.Fill))
		ui.Show(p.Open.Get, func() {
			ui.Text(p.Chosen).Style(mutedText())
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true)).Children(func() {
				button("ghost", nil, word("photos.all"), func() { p.ChooseAll(true) }).Style(s.Grow(1))
				button("ghost", nil, word("photos.none"), func() { p.ChooseAll(false) }).Style(s.Grow(1))
			})
			p.Grid(92)
		})
	})
}

// partsText counts the files of a post that are complete: "3 of 12 files".
func partsText(j jobs.Job) string {
	if j.FilesAll < 2 {
		return ""
	}
	return i18n.F(lang(), "state.files", j.FilesDone, j.FilesAll)
}

// look shows the pictures of r inside Keepin, one after another. The clip of
// a live photo plays.
func (a *app) look(r row) {
	if !slices.ContainsFunc(r.names(), func(name string) bool { _, err := os.Stat(filepath.Join(a.dir, name)); return err == nil }) {
		a.toast(tr("File ini sudah tidak ada di Keepin.", "This file is no longer in Keepin."), "", nil)
		return
	}
	page := ui.NewSignal(0)
	a.sheet.show(r.Title, func() { a.lookSheet(r, page) })
}

// stillSide is the longer side of a saved picture shown large.
const stillSide = 1600

// still reads the picture at path, which Android decodes where Go cannot.
func (a *app) still(path string) (*ui.Bitmap, error) {
	b, err := hostfs.ReadPicture(path)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var img image.Image
	if img, err = a.pictures.decode(ctx, b); err != nil {
		return nil, err
	}
	return ui.NewBitmap(pics.Fit(img, stillSide)), nil
}

func (a *app) lookSheet(r row, page *ui.Signal[int]) {
	c := ui.Current()
	names := r.names()
	at := func() row { return r.one(names[min(page.Get(), len(names)-1)]) }
	shown, failed := ui.NewSignal[*ui.Bitmap](nil), ui.NewSignal(false)
	var stills kui.Latest
	ui.Effect(func() {
		one := at()
		stills.Drop()
		shown.Set(nil)
		failed.Set(false)
		if !one.photo() {
			return
		}
		path := a.path(one)
		stills.Do(func(wanted func() bool) {
			bm, err := a.still(path)
			a.onUI(func() {
				if wanted() { // else another picture shows by now
					shown.Set(bm)
					failed.Set(err != nil)
				}
			})
		})
	})
	ui.OnCleanup(stills.Drop)
	ui.ZStack().Style(s.Width(s.Fill), s.Radius(16), s.Overflow(s.Clip), s.Background(black), s.Dynamic(func() s.Attr {
		return s.Height(max(c.Size().Get().Height*0.5, 180))
	})).Children(func() {
		whole := s.Of(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(s.Fill), s.Height(s.Fill))
		ui.Show(func() bool { return shown.Get() != nil }, func() {
			ui.Image(func() ui.ImageSource { return shown.Get() }).Fit(ui.Contain).Style(whole).Label(r.Title)
		}, func() {
			ui.Column().Style(whole, s.Align(s.Center), s.Justify(s.Center), s.TextColor(s.Hex("#A8A29A"))).Children(func() {
				ui.Show(func() bool { return failed.Get() || !at().photo() }, func() { glyph(iconGallery, 40) }, func() {
					ui.Spinner().Style(s.Width(24), s.Height(24)).Label(tr("Memuat gambar", "Loading the picture"))
				})
			})
		})
		ui.Show(func() bool { return !at().photo() }, func() {
			kui.PlayButton(func() string { return i18n.T(lang(), "preview.play") }, func() { a.playHere(ui.Untrack(at)) })
		})
	})
	if len(names) > 1 {
		step := func(by int) func() {
			return func() { page.Set(min(max(page.Peek()+by, 0), len(names)-1)) }
		}
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Justify(s.SpaceBetween), s.PaddingTop(8)).Children(func() {
			disabled(button("ghost", nil, i18n.T(lang(), "preview.prev"), step(-1)), func() bool { return page.Get() == 0 })
			ui.Text(func() string { return i18n.F(lang(), "preview.file", page.Get()+1, len(names)) }).Style(mutedText()).Role(ui.RoleStatus)
			disabled(button("ghost", nil, i18n.T(lang(), "preview.next"), step(1)), func() bool { return page.Get() >= len(names)-1 })
		})
	}
	ui.Row().Style(s.Width(s.Fill), s.Padding(10, 0, 2, 6), s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Column().Style(s.Grow(1), s.Shrink(1), s.Basis(0), s.Gap(4)).Children(func() {
			ui.Text(r.Title).Style(font(16), s.FontWeight(s.Semibold), s.LineHeight(1.3), s.MaxLines(2), s.Ellipsis("…")).Role(ui.RoleHeading).Level(2)
			facts := slices.DeleteFunc([]string{r.origin(), r.Format, size(r.Size)}, func(f string) bool { return f == "" })
			ui.Text(strings.Join(facts, " · ")).Style(mutedText())
		})
		// The file shown; the row's own actions share all of them.
		iconButton(iconShare, tr("Bagikan", "Share"), func() { a.shareFile(ui.Untrack(at)) })
	})
	ui.Show(failed.Get, func() {
		banner("warning", kui.IconAlert, func() string { return i18n.T(lang(), "preview.picture.failed") })
	})
	ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true), s.PaddingTop(6)).Children(func() {
		button("ghost", nil, i18n.T(lang(), "preview.close"), a.sheet.close).Style(s.Grow(1))
		button("secondary", nil, i18n.T(lang(), "preview.play.other"), func() { a.play(ui.Untrack(at)) }).Style(s.Grow(1))
	})
}
