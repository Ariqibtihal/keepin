package main

import (
	"image"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"keepin.my.id/desktop/internal/i18n"
	"keepin.my.id/desktop/internal/settings"
	kui "keepin.my.id/desktop/internal/ui"
)

// What a sheet covers is not drawn while it stands, and is again as soon as a
// finger pulls it down. The navigation is no glass for as long as there is a
// sheet at all.
func TestGlassRestsUnderASheet(t *testing.T) {
	a, tt := start(t, t.TempDir(), &fakeEngine{}, &fakePhone{})
	a.set(func(s *settings.Settings) { kui.SetGlass(s, true) })
	shows(tt, pageSettings, a)
	covers := func() bool { return a.sheet.top.Peek() != 0 }
	over := func(want bool, when string) {
		t.Helper()
		if a.sheet.over.Peek() != want {
			t.Errorf("%s the navigation is glass: %v", when, want)
		}
	}
	step := func(d time.Duration) {
		for end := d / (20 * time.Millisecond); end > 0; end-- {
			tt.Advance(20 * time.Millisecond)
		}
	}
	step(time.Second)
	if covers() {
		t.Fatal("covered without a sheet")
	}
	over(false, "without a sheet")
	a.askTint()
	step(200 * time.Millisecond)
	over(true, "as the sheet comes up")
	if covers() {
		t.Error("the page went while the sheet came up")
	}
	until(t, tt, "the sheet over it", func() bool { step(100 * time.Millisecond); return covers() })

	r, ok := tt.Find(i18n.T(lang(), "settings.tint.note"))
	if !ok {
		t.Fatal("no sheet")
	}
	at := ui.Point{X: r.X + 20, Y: r.Y + 5}
	tt.FingerDown(at)
	for i := range 8 {
		tt.FingerMove(ui.Point{X: at.X, Y: at.Y + float32(i+1)*12})
		tt.Advance(16 * time.Millisecond)
	}
	if covers() {
		t.Error("no page while a finger pulls the sheet down")
	}
	over(true, "as a finger pulls the sheet")
	tt.FingerUp(ui.Point{X: at.X, Y: at.Y + 96})
	a.sheet.open.Set(true)
	until(t, tt, "the sheet over it again", func() bool { step(100 * time.Millisecond); return covers() })
	a.sheet.close()
	tt.Frame()
	if covers() {
		t.Error("no page as the sheet goes")
	}
	over(true, "as the sheet goes")
	step(time.Second)
	over(false, "without the sheet")
}

// What is not drawn under a sheet that stands is not missed: the window looks as
// it did while all was drawn.
func TestNothingMissingAroundASheet(t *testing.T) {
	for _, glass := range []bool{false, true} {
		a, tt := start(t, t.TempDir(), &fakeEngine{}, &fakePhone{})
		tt.SetInsets(34, 0, 48, 0)
		a.set(func(s *settings.Settings) {
			s.Backdrop = settings.Backdrop{Kind: settings.BackdropWaves, Clear: 100}
			kui.SetGlass(s, glass)
			s.Backdrop.Moves = false
		})
		shows(tt, pageSettings, a)
		tt.Scroll(ui.Point{X: 200, Y: 300}, 0, 200)
		for _, open := range []func(){a.askTint, a.askBackdrop, func() { a.sheet.ask("Yakin?", "Tidak bisa dibatalkan.", "Ya", func() {}) }} {
			// The drawings are made off the window's thread.
			steady := func() (img *image.RGBA) {
				t.Helper()
				until(t, tt, "all drawn", func() bool {
					was := img
					for range 40 {
						time.Sleep(5 * time.Millisecond)
						tt.Frame()
					}
					img = tt.Image()
					return was != nil && slices.Equal(was.Pix, img.Pix)
				})
				return img
			}
			open()
			until(t, tt, "the sheet standing", func() bool { tt.Advance(50 * time.Millisecond); return a.sheet.top.Peek() != 0 })
			now := steady()
			a.sheet.top.Set(0) // as while it moves: all is drawn
			was := steady()
			b := was.Bounds()
			differ := 0
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					if was.At(x, y) != now.At(x, y) {
						differ++
					}
				}
			}
			if differ > 0 {
				t.Errorf("glass %v: %d pixels look different", glass, differ)
			}
			a.sheet.close()
			tt.Advance(time.Second)
		}
	}
}

// A picture that shows from its top to its bottom has nowhere to go up or down:
// a finger that sets off so on its preview scrolls the sheet. Made larger, it
// follows the finger.
func TestFingerOnThePicturesPreview(t *testing.T) {
	a, tt := start(t, t.TempDir(), &fakeEngine{}, &fakePhone{})
	tt.Resize(360, 740)
	if err := os.WriteFile(a.backdropFile(), photo(1600, 900, 220), 0o600); err != nil {
		t.Fatal(err)
	}
	a.set(func(s *settings.Settings) { s.Backdrop = settings.Backdrop{Kind: settings.BackdropPicture, Clear: 100} })
	shows(tt, pageSettings, a)
	a.askBackdrop()
	name := i18n.T(lang(), "settings.backdrop.place")
	var frame ui.Rect
	still := func() {
		until(t, tt, "the preview", func() bool {
			was := frame
			for range 30 {
				time.Sleep(5 * time.Millisecond)
				tt.Advance(20 * time.Millisecond)
			}
			p, ok := tt.AccessByRole(ui.RoleImage, name)
			frame = p.Bounds
			return ok && frame.H > 100 && frame == was
		})
	}
	up := func() {
		at := ui.Point{X: frame.X + frame.W/2, Y: frame.Y + frame.H/2}
		path := []ui.Point{{X: 1, Y: -12}, {X: 1, Y: -40}, {X: 2, Y: -80}, {X: 2, Y: -120}}
		for range 20 { // it stops before it lifts, and throws nothing
			path = append(path, ui.Point{X: 2, Y: -120})
		}
		swipe(tt, at, path...)
	}
	until(t, tt, "the sheet standing", func() bool { tt.Advance(50 * time.Millisecond); return a.sheet.top.Peek() != 0 })
	still()
	// It is read off the window's thread, and goes across from then on.
	until(t, tt, "the picture read", func() bool {
		at := ui.Point{X: frame.X + frame.W/2, Y: frame.Y + frame.H/2}
		swipe(tt, at, ui.Point{X: -12}, ui.Point{X: -30}, ui.Point{X: -50})
		time.Sleep(200 * time.Millisecond) // it is kept a moment after
		tt.Frame()
		return a.prefs.Peek().Backdrop.X != 0
	})
	was := frame
	up()
	still()
	if was.Y-frame.Y < 50 || a.prefs.Peek().Backdrop.Y != 0 {
		t.Errorf("the sheet went from %v to %v, the picture to %+v", was, frame, a.prefs.Peek().Backdrop)
	}
	a.set(func(s *settings.Settings) { s.Backdrop.Zoom = 100 })
	still()
	was = frame
	up()
	until(t, tt, "the picture placed", func() bool { tt.Advance(50 * time.Millisecond); return a.prefs.Peek().Backdrop.Y > 0 })
	still()
	if frame != was {
		t.Errorf("the sheet went from %v to %v with the picture", was, frame)
	}
}

// The background is behind Android's bars, too, and stays where it is while the
// keyboard comes and goes: it once moved up and grew smaller with the page.
func TestBackgroundStaysBehindTheKeyboard(t *testing.T) {
	a, tt := start(t, t.TempDir(), &fakeEngine{}, &fakePhone{})
	tt.Resize(360, 740)
	if err := os.WriteFile(a.backdropFile(), photo(900, 1600, 120), 0o600); err != nil {
		t.Fatal(err)
	}
	tt.SetInsets(34, 0, 48, 0)
	plain := tt.Image()
	a.set(func(s *settings.Settings) {
		s.Backdrop = settings.Backdrop{Kind: settings.BackdropPicture, Clear: 100}
		s.Glass = true
	})
	steady := func() (img *image.RGBA) {
		until(t, tt, "the background", func() bool {
			was := img
			time.Sleep(150 * time.Millisecond)
			tt.Advance(100 * time.Millisecond)
			img = tt.Image()
			return was != nil && slices.Equal(was.Pix, img.Pix) && img.At(2, 300) != plain.At(2, 300)
		})
		return img
	}
	before := steady()
	for _, y := range []int{4, 30, 700, 735} { // the bars at the top and at the bottom
		if before.At(2, y) == plain.At(2, y) {
			t.Errorf("no background at %d", y)
		}
	}
	tt.SetInsets(34, 0, 330, 0)
	after := steady()
	for y := range 400 {
		if before.At(2, y) != after.At(2, y) {
			t.Fatalf("with the keyboard the background moved, at %d", y)
		}
	}
}

// On its side a phone keeps its camera and its bar left and right of the page:
// the background goes on under them.
func TestBackgroundReachesTheSides(t *testing.T) {
	a, tt := start(t, t.TempDir(), &fakeEngine{}, &fakePhone{})
	tt.Resize(900, 400)
	tt.SetInsets(0, 40, 0, 48)
	for _, moves := range []bool{false, true} {
		a.set(func(s *settings.Settings) {
			s.Backdrop = settings.Backdrop{Kind: settings.BackdropWaves, Clear: 100, Moves: moves}
		})
		until(t, tt, "the background at both sides", func() bool {
			img := tt.Image()
			b := img.Bounds()
			// Down the page it changes, where the bare page does not.
			changes := func(x int) bool { return img.At(x, b.Max.Y*6/10) != img.At(x, 3) }
			return b != image.Rectangle{} && changes(3) && changes(b.Max.X-4)
		})
		a.set(func(s *settings.Settings) { s.Backdrop.Kind = settings.BackdropNone })
		tt.Frame()
	}
}
