package main

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"keepin.my.id/desktop/internal/i18n"
	"keepin.my.id/desktop/internal/settings"
	kui "keepin.my.id/desktop/internal/ui"
)

// The glass of the navigation is drawn while it can be seen: not under a sheet
// that stands over it, but again as soon as a finger pulls that down.
func TestGlassRestsUnderASheet(t *testing.T) {
	a, tt := start(t, t.TempDir(), &fakeEngine{}, &fakePhone{})
	a.set(func(s *settings.Settings) { kui.SetGlass(s, true) })
	shows(tt, pageSettings, a)
	covers := func() bool { return a.sheet.covers.Peek() }
	step := func(d time.Duration) {
		for end := d / (20 * time.Millisecond); end > 0; end-- {
			tt.Advance(20 * time.Millisecond)
		}
	}
	step(time.Second)
	if covers() {
		t.Fatal("covered without a sheet")
	}
	a.askTint()
	step(200 * time.Millisecond)
	if covers() {
		t.Error("the glass went while the sheet came up")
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
		t.Error("no glass while a finger pulls the sheet down")
	}
	tt.FingerUp(ui.Point{X: at.X, Y: at.Y + 96})
	a.sheet.open.Set(true)
	until(t, tt, "the sheet over it again", func() bool { step(100 * time.Millisecond); return covers() })
	a.sheet.close()
	tt.Frame()
	if covers() {
		t.Error("no glass as the sheet goes")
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
			// From the top to the bottom it changes, where the bare page does not.
			changes := func(x int) bool { return img.At(x, b.Max.Y-3) != img.At(x, 3) }
			return b != image.Rectangle{} && changes(3) && changes(b.Max.X-4)
		})
		a.set(func(s *settings.Settings) { s.Backdrop.Kind = settings.BackdropNone })
		tt.Frame()
	}
}
