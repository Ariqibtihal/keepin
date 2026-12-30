package main

import (
	"context"
	"os"
	"path/filepath"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"
	"keepin.my.id/desktop/internal/history"
	"keepin.my.id/desktop/internal/hostfs"
	"keepin.my.id/desktop/internal/i18n"
	"keepin.my.id/desktop/internal/settings"
	kui "keepin.my.id/desktop/internal/ui"
)

// tintNames are the colors in use, both where the dark has its own.
func (a *app) tintNames() string {
	p := a.prefs.Get()
	light := kui.TintName(lang(), p.Tint)
	if p.TintDark == "" {
		return light
	}
	return light + " · " + kui.TintName(lang(), p.DarkTint())
}

// chooser gives the choosers of the desktop, which are the same here, what they
// read and change.
func (a *app) chooser(wide int) kui.Look {
	window := ui.Current().Size()
	l := kui.Look{Lang: lang, Settings: a.prefs.Get, Change: func(fn func(*settings.Settings)) { _ = a.set(fn) }, Scale: textScale,
		Tint: a.tint, Version: a.backVersion.Get, Picture: func() []byte { data, _ := os.ReadFile(a.backdropFile()); return data },
		HasPicture: func() bool { _, err := os.Stat(a.backdropFile()); return err == nil },
		Switch:     func(on *ui.Signal[bool], name string) { mobile.Switch(on, name) },
		Columns: func() int {
			switch {
			case window.Get().Width >= 600:
				return wide
			case textScale > 1.25:
				return 2 // room for the names
			}
			return 3
		}}
	l.ChoosePicture, l.Preview = a.choosePicture, true
	return l
}

// asks shows a chooser in a sheet, over the pages that change with it.
func (a *app) asks(key string, wide int, chooser func(kui.Look)) {
	name := i18n.T(lang(), key)
	a.sheet.show(name, func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(4, 4, 8, 4), s.Gap(12)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				section(name)
				ui.Text(i18n.T(lang(), key+".note")).Style(mutedText())
			})
			chooser(a.chooser(wide))
		})
	})
}

func (a *app) askTint() {
	a.asks("settings.tint", 6, kui.TintChooser)
}
func (a *app) askBackdrop() { a.asks("settings.backdrop", 5, kui.BackdropChooser) }

// askRows chooses the cards behind the downloads in glass, shown on the newest
// of them.
func (a *app) askRows() {
	a.asks("settings.rows", 1, func(l kui.Look) {
		kui.RowsChooser(l, func(percent func() int) {
			rows := ui.Untrack(a.listed.Get)
			if len(rows) == 0 {
				rows = []row{{Entry: history.Entry{Title: "Keepin", Platform: "youtube", Format: "MP4 · 1080p", Seconds: 75, Size: 24_100_000, At: time.Now()}}}
			}
			for _, r := range rows[:min(2, len(rows))] {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4), kui.RowPane(percent)).Children(func() {
					ui.Row().Style(s.Grow(1), s.Shrink(1), s.Basis(0), s.Padding(8, 0), s.Gap(12), s.Align(s.Center)).Children(func() { a.rowFace(r, rowFacts(r, clock(r.At))) })
					ui.Column().Style(s.Width(48), s.Align(s.Center), s.NoShrink(true)).Children(func() { glyph(iconMore, 20) })
				})
			}
		})
	})
}

// backdropFile is the user's picture behind the pages.
func (a *app) backdropFile() string { return filepath.Join(a.root, "backdrop.jpg") }

// backdrop is the layer behind the pages.
func (a *app) backdrop() {
	kui.BackdropLayer(kui.BackdropOptions{
		Kind: func() settings.Backdrop { return a.prefs.Get().Backdrop },
		Tint: a.tint, Version: a.backVersion.Get,
		Picture: func() []byte { data, _ := os.ReadFile(a.backdropFile()); return data },
		Stir:    &a.stir,
		// A video has the phone's work for itself, and a sheet that lies over the
		// page. The one that chooses what moves shows it itself, but for a picture.
		Rest: func() bool {
			if a.savesPower.Get() || a.player.now.Get() != nil {
				return true
			}
			b := a.sheet.body.Get()
			chosen := b != nil && b.label == i18n.T(lang(), "settings.backdrop") && a.prefs.Get().Backdrop.Kind == settings.BackdropPicture
			return a.sheet.open.Get() && !chosen
		},
	})
	a.askPower()
}

// askPower asks whether the phone saves its battery, off the window's thread.
func (a *app) askPower() {
	go func() {
		saves := a.phone.SavesPower()
		a.onUI(func() { a.savesPower.Set(saves) })
	}()
}

// choosePicture asks for a picture, and shows it behind the pages. Android
// itself reads it, whose cameras take kinds Go does not know.
func (a *app) choosePicture() {
	go func() {
		// Beside the one in use, which stays when this fails.
		to := a.backdropFile() + ".new"
		chosen, err := a.phone.PickPicture(context.Background(), to, kui.PictureSide)
		if err == nil && chosen {
			err = hostfs.Replace(to, a.backdropFile())
		}
		if err != nil {
			_ = os.Remove(to)
		}
		a.onUI(func() {
			switch {
			case err != nil:
				a.sheet.close() // it would cover what is said
				a.toast(i18n.T(lang(), "settings.backdrop.failed"), "", nil)
			case chosen:
				a.backVersion.Set(a.backVersion.Peek() + 1)
				_ = a.set(kui.ShowPicture)
			}
		})
	}()
}
