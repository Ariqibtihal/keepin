package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"keepin.my.id/desktop/cmd/keepin-mobile/phone"
	"keepin.my.id/desktop/internal/apperr"
	"keepin.my.id/desktop/internal/diag"
	"keepin.my.id/desktop/internal/history"
	"keepin.my.id/desktop/internal/hostfs"
	"keepin.my.id/desktop/internal/i18n"
	"keepin.my.id/desktop/internal/jobs"
	"keepin.my.id/desktop/internal/media/piccheck"
	"keepin.my.id/desktop/internal/planner"
	"keepin.my.id/desktop/internal/settings"
	kui "keepin.my.id/desktop/internal/ui"
)

// row is a finished download as the lists show it. The history and the
// files are two things: taking an entry off the history leaves its file,
// which Keepin's list of files still shows, and deleting a file leaves its
// entry.
type row struct {
	history.Entry
	// Name is the file in Keepin's folder, "" when it is gone. A post of
	// pictures has several, whose names are Names, the first of them Name.
	Name  string
	Names []string
	// Listed tells that the history has it.
	Listed bool
}

func (r row) audio() bool { return r.Ext == ".m4a" || r.Ext == ".mp3" || r.Ext == ".webm" }

func (a *app) path(r row) string { return filepath.Join(a.dir, r.Name) }

// media is the file a picture of r can be taken from, "" without one.
func (a *app) media(r row) string {
	if r.Name == "" {
		return ""
	}
	return a.path(r)
}

func (a *app) loadSettings() {
	path := filepath.Join(a.root, "settings.json")
	a.settings = &settings.Store{Path: path, Replace: hostfs.Replace, Language: func() string { return string(i18n.Best(a.phone.Languages())) }}
	_, missing := os.Stat(path)
	if _, err := a.settings.Load(); err != nil {
		log.Printf("keepin: settings: %v", err)
	}
	a.unread = a.settings.Unread()
	if a.fresh = errors.Is(missing, fs.ErrNotExist); a.fresh {
		// One transfer at a time until the user asks for more: phones have
		// less memory and bandwidth than the computers the default is for.
		if _, err := a.settings.Update(func(s *settings.Settings) { s.MaxActive = 1 }); err != nil {
			log.Printf("keepin: settings: %v", err)
		}
	}
	a.prefs.Set(a.settings.Current())
	setLang(a.prefs.Peek().Language)
}

// set changes the settings, saves them and applies them at once.
func (a *app) set(edit func(*settings.Settings)) error {
	was := a.prefs.Peek()
	now, err := a.settings.Update(edit)
	if err != nil {
		a.toast(tr("Pengaturan gagal disimpan.", "The settings could not be saved."), "", nil)
		return err
	}
	a.queue.SetMaxActive(now.MaxActive)
	if now.Language != was.Language {
		setLang(now.Language)
		a.say("")
	}
	a.prefs.Set(now)
	if now.Language != was.Language || now.Theme != was.Theme || now.Font != was.Font { // the view follows the colors
		a.dress()
	}
	a.readLate()
	return nil
}

// readLate goes the settings' way out once a file that could not be read at
// start has been, by whichever change: until then the system's is taken.
func (a *app) readLate() {
	if !a.unread || a.settings.Unread() {
		return
	}
	a.unread = false
	if a.route == nil {
		return
	}
	a.route.Use(a.prefs.Peek().Network)
	if a.network != nil {
		a.network.Refresh()
	}
	a.routeChanged()
}

// tint is the tint that shows: the chosen one, or with the setting on that of
// the picture of the video found or downloading.
func (a *app) tint(dark bool) string {
	p, found := a.prefs.Get(), ""
	chosen := p.Tint
	if dark {
		chosen = p.DarkTint()
	}
	if !p.FollowPicture {
		return chosen
	}
	if a.lookup.Get() != nil {
		found = a.thumbTint.Get()
	}
	return a.pictures.tints.Tint(chosen, found, a.jobs.Get())
}

// dress gives Android the theme, and the colors, font and words of its own
// part.
func (a *app) dress() {
	p, t := a.prefs.Peek(), phoneTexts()
	light, dark := ui.Untrack(func() string { return a.tint(false) }), ui.Untrack(func() string { return a.tint(true) })
	t.Light.Text, t.Light.Hint, t.Light.Fill = kui.FieldColors(light, false)
	t.Dark.Text, t.Dark.Hint, t.Dark.Fill = kui.FieldColors(dark, true)
	t.Font = a.fontFile()
	a.phone.Dress(p.Theme, t)
}

func (a *app) loadHistory() {
	a.diag = &diag.Log{Dir: filepath.Join(a.root, "logs")}
	a.history = history.New(filepath.Join(a.root, "history.json"), hostfs.Replace)
	if err := a.history.Load(); err != nil {
		log.Printf("keepin: history: %v", err)
		a.fail(tr("Riwayat sebelumnya tidak bisa dibaca. File tetap ada di Keepin.", "The earlier history could not be read. The files are still in Keepin."))
	}
	a.pictures = newPictures(filepath.Join(a.root, "pictures"), a.phone, a.onUI)
	a.pictures.learned = a.learn
}

// learn fills in what an entry made from a file alone does not say.
func (a *app) learn(id string, p phone.Picture) {
	err := a.history.Change(id, func(e *history.Entry) {
		if len(e.Files) > 0 || piccheck.Named(e.Path) {
			return // a picture has no length, and no class of a video
		}
		if e.Seconds == 0 {
			e.Seconds = int((p.Millis + 500) / 1000)
		}
		if class := min(p.Width, p.Height); class > 0 && !strings.Contains(e.Format, "·") {
			e.Format += fmt.Sprintf(" · %dp", class)
		}
	})
	if err == nil {
		a.refresh()
	}
}

// savedFiles are the finished files in Keepin's folder, the newest first.
// Work directories, symlinks and empty reservations are not.
func (a *app) savedFiles() ([]os.FileInfo, error) {
	entries, err := os.ReadDir(a.dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var files []os.FileInfo
	for _, e := range entries {
		// A title may begin with dots; any other hidden file is not a result.
		if !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".") && !isMedia(e.Name()) {
			continue
		}
		if f, err := e.Info(); err == nil && f.Size() > 0 {
			files = append(files, f)
		}
	}
	slices.SortStableFunc(files, func(a, b os.FileInfo) int { return b.ModTime().Compare(a.ModTime()) })
	return files, nil
}

func isMedia(name string) bool {
	return slices.Contains([]string{".mp4", ".m4a", ".mp3", ".webm"}, strings.ToLower(filepath.Ext(name))) || piccheck.Named(name)
}

func (a *app) entryOf(f os.FileInfo) history.Entry {
	name, ext := f.Name(), filepath.Ext(f.Name())
	return history.Entry{Key: fileID(name), Title: strings.TrimSuffix(name, ext), Ext: strings.ToLower(ext),
		Format: strings.ToUpper(strings.TrimPrefix(ext, ".")), Size: f.Size(), Path: filepath.Join(a.dir, name), At: f.ModTime().UTC()}
}

// importFiles puts the files of a Keepin that kept no history into it, once:
// later, a file without an entry is one whose entry the user removed.
func (a *app) importFiles() {
	mark := filepath.Join(a.root, "history-imported")
	if _, err := os.Stat(mark); err == nil {
		return
	}
	files, err := a.savedFiles()
	if err != nil {
		return
	}
	have := map[string]bool{}
	for _, e := range a.history.Entries() {
		for _, path := range e.Paths() {
			have[filepath.Base(path)] = true
		}
	}
	for _, f := range slices.Backward(files) {
		if !have[f.Name()] && a.history.Add(a.entryOf(f)) != nil {
			return // tried again at the next start
		}
	}
	_ = os.WriteFile(mark, nil, 0o600)
}

// refresh reads the history and Keepin's folder again.
func (a *app) refresh() {
	files, err := a.savedFiles()
	if err != nil {
		a.fail(tr("Penyimpanan Keepin tidak bisa dibuka.", "Keepin's storage could not be opened."))
		return
	}
	free := map[string]os.FileInfo{}
	for _, f := range files {
		free[f.Name()] = f
	}
	owner := map[string]row{}
	var listed []row
	for _, e := range a.history.Entries() {
		r := row{Entry: e, Listed: true}
		var total int64
		for _, path := range e.Paths() {
			// A name used again after its file was deleted is the newer entry's.
			name := filepath.Base(path)
			if f := free[name]; f != nil {
				delete(free, name)
				r.Names = append(r.Names, name)
				total += f.Size()
			}
		}
		if len(r.Names) > 0 {
			r.Name, r.Size = r.Names[0], total
		}
		for _, name := range r.Names {
			owner[name] = r
		}
		listed = append(listed, r)
	}
	// By day, also after files of an earlier Keepin joined the list.
	slices.SortStableFunc(listed, func(a, b row) int { return b.At.Compare(a.At) })
	var saved []row
	for _, f := range files {
		r, ok := owner[f.Name()]
		if ok && f.Name() != r.Name {
			continue // one row for the files of a post
		}
		if !ok {
			r = row{Entry: a.entryOf(f), Name: f.Name()}
		}
		saved = append(saved, r)
	}
	a.newDay()
	a.listed.Set(listed)
	a.files.Set(saved)
}

// formatName describes a result for the history as Windows does: "MP4 ·
// 1080p".
func formatName(j jobs.Job) string {
	if j.Option.Kind == planner.Photo {
		return history.Types(j.Paths)
	}
	name := strings.ToUpper(strings.TrimPrefix(filepath.Ext(j.Path), "."))
	if j.Option.Kind == planner.Video && j.Option.Class > 0 {
		name += fmt.Sprintf(" · %dp", j.Option.Class)
	}
	return name
}

// finished records a job that saved its file, on the queue's goroutine, and
// copies the file where the settings say.
func (a *app) finished(j jobs.Job) {
	name := filepath.Base(j.Path)
	prefs := a.settings.Current()
	kept := false
	if prefs.KeepHistory() {
		err := a.history.Add(history.Entry{Key: j.Key, Title: j.Title, Platform: j.Platform, Format: formatName(j),
			Ext: strings.ToLower(filepath.Ext(name)), Size: j.Size, Path: j.Path, Files: history.Names(j.Paths), At: time.Now().UTC(),
			Author: j.Author, Seconds: int(j.Lasts().Round(time.Second).Seconds()), Part: j.Part})
		if err != nil {
			log.Printf("keepin: history: %v", err)
		}
		kept = err == nil
	}
	if !kept {
		a.pictures.copy(j.Key, fileID(name))
	}
	_ = a.phone.Finished(tr("Unduhan selesai", "Download finished"), j.Title)
	if !prefs.Gallery && prefs.CopyTo == "" {
		return
	}
	a.service.copying(1)
	go func() {
		defer a.service.copying(-1)
		ctx := context.Background()
		wrong := func(said string) {
			// At once: the user may come back during the other copy.
			a.service.copyFailed(copyFailure{j.ID, j.Title, said})
			a.onUI(func() { a.toast(said, "", nil) })
		}
		// Every file of a post of pictures, also after one fails, told once.
		all := func(copy func(path, name string) error) error {
			var errs []error
			for _, path := range j.Files() {
				errs = append(errs, copy(path, filepath.Base(path)))
			}
			return errors.Join(errs...)
		}
		if prefs.Gallery {
			// Android 8 and 9 have none, and the settings do not offer it.
			if err := all(func(path, name string) error {
				_, err := a.phone.Gallery(ctx, path, name, mimeOf(name))
				return err
			}); err != nil && !errors.Is(err, errors.ErrUnsupported) {
				log.Printf("keepin: gallery: %v", err)
				said := tr("Gagal menyimpan ke galeri. File tetap ada di Keepin.", "Could not save to the gallery. The file is still in Keepin.")
				if strings.HasPrefix(mimeOf(name), "audio/") {
					said = tr("Gagal menyimpan ke Musik. File tetap ada di Keepin.", "Could not save to Music. The file is still in Keepin.")
				}
				wrong(said)
			}
		}
		if prefs.CopyTo != "" {
			if err := all(func(path, name string) error { return a.phone.CopyTo(ctx, prefs.CopyTo, path, name, mimeOf(name)) }); err != nil {
				log.Printf("keepin: copy: %v", err)
				wrong(tr("Gagal menyalin ke folder pilihan. File tetap ada di Keepin.", "Could not copy to your folder. The file is still in Keepin."))
			}
		}
	}()
}

// forget takes an entry off the history. Its file stays, and so does the
// picture as long as the file does.
func (a *app) forget(r row) {
	if err := a.history.Remove(r.Key); err != nil {
		a.toast(tr("Riwayat gagal disimpan.", "The history could not be saved."), "", nil)
		return
	}
	a.orphan(r)
	a.refresh()
}

func (a *app) orphan(r row) {
	switch {
	case r.Name == "":
		a.pictures.remove(r.Key)
	case r.Key != fileID(r.Name):
		a.pictures.move(r.Key, fileID(r.Name))
	}
}

func (a *app) clearHistory() {
	rows := a.listed.Peek()
	if err := a.history.Clear(); err != nil {
		a.toast(tr("Riwayat gagal dihapus.", "The history could not be cleared."), "", nil)
		return
	}
	for _, r := range rows {
		a.orphan(r)
	}
	a.refresh()
	a.toast(tr("Riwayat dikosongkan. File tidak dihapus.", "History cleared. No file was deleted."), "", nil)
}

// deleteFile deletes the files of r, and with them its place in the history and
// in the queue.
func (a *app) deleteFile(r row) {
	if err := a.removeAll(r); err != nil {
		a.refresh() // some of them may be gone
		a.toast(tr("File gagal dihapus.", "The file could not be deleted."), "", nil)
		return
	}
	if r.Listed {
		if err := a.history.Remove(r.Key); err != nil {
			a.toast(tr("Riwayat gagal disimpan.", "The history could not be saved."), "", nil)
			a.refresh()
			return
		}
	}
	a.pictures.remove(r.Key)
	for _, j := range a.queue.Snapshot() {
		if j.State == jobs.Done && slices.ContainsFunc(r.names(), func(n string) bool { return filepath.Join(a.dir, n) == j.Path }) {
			a.queue.Remove(j.ID)
		}
	}
	a.refresh()
	a.toast(tr("File dihapus dari Keepin.", "File deleted from Keepin."), "", nil)
}

// record notes a failure in the local diagnostics: its code, platform and
// step, never a link or a title.
func (a *app) record(code apperr.Code, platform, stage string) {
	if code == "" || code == apperr.Canceled {
		return
	}
	_ = a.diag.Record(diag.Event{Kind: "job", Code: string(code), Platform: platform, Stage: stage, Version: a.version})
}

// away runs what waits for the phone off the window's thread, and says what
// came of it.
func (a *app) away(fn func() string) {
	go func() {
		if said := fn(); said != "" {
			a.onUI(func() { a.toast(said, "", nil) })
		}
	}()
}

func (a *app) saveCopy(r row) string {
	if len(r.names()) > 1 {
		return a.copyAll(r)
	}
	saved, err := a.phone.SaveCopy(a.path(r), r.Name)
	switch {
	case err != nil:
		return tr("Salinan gagal disimpan.", "The copy could not be saved.")
	case saved != "":
		return tr("Salinan tersimpan.", "Copy saved.")
	}
	return ""
}

// askGallery learns whether this phone has a gallery Keepin can write to.
func (a *app) askGallery() {
	has, err := a.phone.HasGallery(context.Background())
	if err != nil {
		log.Printf("keepin: gallery: %v", err)
		return
	}
	a.onUI(func() { a.noGallery.Set(!has) })
}

func (a *app) toGallery(r row) {
	saving, failed := tr("Menyimpan ke galeri…", "Saving to the gallery…"),
		tr("Gagal menyimpan ke galeri. Periksa ruang kosong di HP.", "Could not save to the gallery. Check the phone's free space.")
	if r.audio() {
		saving, failed = tr("Menyimpan ke Musik…", "Saving to Music…"),
			tr("Gagal menyimpan ke Musik. Periksa ruang kosong di HP.", "Could not save to Music. Check the phone's free space.")
	}
	a.toast(saving, "", nil)
	a.away(func() string {
		var folders []string // the clip of a live photo goes to another
		err := a.each(r, func(path, name string) error {
			folder, err := a.phone.Gallery(context.Background(), path, name, mimeOf(name))
			if err == nil && !slices.Contains(folders, folder) {
				folders = append(folders, folder)
			}
			return err
		})
		switch {
		case errors.Is(err, errors.ErrUnsupported):
			// Android 8 and 9: the user picks the folder.
			return a.saveCopy(r)
		case err != nil:
			return failed
		}
		return trf("Tersimpan di %s.", "Saved in %s.", strings.Join(folders, i18n.T(lang(), "list.comma")))
	})
}

func (a *app) play(r row) {
	a.away(func() string {
		if _, err := os.Stat(a.path(r)); err != nil {
			return tr("File ini sudah tidak ada di Keepin.", "This file is no longer in Keepin.")
		}
		if a.phone.Play(a.path(r), mimeOf(r.Name)) != nil {
			if r.photo() {
				return tr("Tidak ada aplikasi yang bisa membuka file ini.", "No app can open this file.")
			}
			return tr("Tidak ada aplikasi yang bisa memutar file ini.", "No app can play this file.")
		}
		return ""
	})
}

func (a *app) shareFile(r row) {
	a.away(func() string {
		var paths []string
		_ = a.each(r, func(path, _ string) error { paths = append(paths, path); return nil })
		if a.phone.Share(paths) != nil {
			return tr("File gagal dibagikan.", "The file could not be shared.")
		}
		return ""
	})
}
