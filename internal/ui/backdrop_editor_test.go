package ui

import (
	"image"
	"image/color"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"keepin.my.id/desktop/internal/i18n"
	"keepin.my.id/desktop/internal/pictures"
	"keepin.my.id/desktop/internal/settings"
)

// The user's picture is placed on its preview, by the mouse, a finger that sets
// off across or down, the arrow keys and two fingers, and stays so.
func TestPlaceThePicture(t *testing.T) {
	kept := &fakeBackdrop{data: pictures.Encode(loudPicture(1200, 400))}
	st := settings.Defaults()
	st.Backdrop = settings.Backdrop{Kind: settings.BackdropPicture, Clear: 100}
	h := lookHarness(t, st, func(d *Deps) {
		d.Backdrop = kept
		d.ChoosePicture = func() (string, error) { return "", nil }
		if _, err := d.Settings.Update(func(s *settings.Settings) { s.Backdrop = st.Backdrop }); err != nil {
			t.Fatal(err)
		}
	})
	name := i18n.T(i18n.ID, "settings.backdrop.place")
	var frame ui.Rect
	h.until("the preview, where it stays", func() bool {
		h.settle()
		was := frame
		a, ok := h.tt.AccessByRole(ui.RoleImage, name)
		frame = a.Bounds
		return ok && frame.H > 100 && frame == was
	})
	place := func() settings.Backdrop { h.settle(); return h.saved().Backdrop }
	saved := func(what string, ok func(b settings.Backdrop) bool) {
		t.Helper()
		h.until(what, func() bool { return ok(place()) })
	}
	mid := ui.Point{X: frame.X + frame.W/2, Y: frame.Y + frame.H/2}

	// Three times as wide as high, in a window that is higher: it goes across only.
	h.tt.Drag(mid, ui.Point{X: mid.X + frame.W/4, Y: mid.Y + 30})
	saved("dragged to the right", func(b settings.Backdrop) bool { return b.X < -20 && b.Y == 0 })
	was := place().X
	if err := h.tt.Focus(name); err != nil {
		t.Fatal(err)
	}
	h.tt.Key(0, ui.KeyLeft)
	saved("moved by a key", func(b settings.Backdrop) bool { return b.X > was })

	h.tt.Pinch(mid, 1.5)
	saved("made larger", func(b settings.Backdrop) bool { return b.Zoom >= 45 && b.Zoom <= 55 })
	at := place()
	h.tt.FingerDown(mid) // down first, then across
	for _, d := range [][2]float32{{0, 12}, {0, 30}, {20, 45}, {40, 60}} {
		h.tt.FingerMove(ui.Point{X: mid.X + d[0], Y: mid.Y + d[1]})
		h.tt.Frame()
	}
	h.tt.FingerUp(ui.Point{X: mid.X + 40, Y: mid.Y + 60})
	saved("pulled down and across by a finger", func(b settings.Backdrop) bool { return b.Y < at.Y-20 && b.X < at.X })
	h.shot("latar-gambar")

	// Another picture begins from its middle.
	next := h.saved()
	if ShowPicture(&next); next.Backdrop.X != 0 || next.Backdrop.Y != 0 || next.Backdrop.Zoom != 0 || next.Backdrop.Blur != 0 || next.Backdrop.Clear != 100 {
		t.Errorf("another picture shows as %+v", next.Backdrop)
	}
}

// A color mixed in is chosen by its dot, shows in what is drawn, and goes again.
func TestMixAColor(t *testing.T) {
	st := settings.Defaults()
	st.Tint = "sea"
	h := lookHarness(t, st, nil)
	h.pick("Ombak")
	plain := drawnFor{Backdrop: h.saved().Backdrop, tint: "sea", dark: true}.paints()
	dot, ok := h.tt.AccessByRole(ui.RoleRadio, "Tanpa campuran")
	if !ok || !dot.Checked || dot.Bounds.W < 40 {
		t.Fatalf("no mix at first: %+v, %v", dot, ok)
	}
	// One dot is chosen, and the cards above are of one height.
	chosen, tall := 0, map[float32]bool{}
	for _, b := range h.tt.AccessAll() {
		switch {
		case b.Role != ui.RoleRadio:
		case b.Bounds.W == 44 && b.Bounds.H == 44 && b.Checked:
			chosen++
		case slices.Contains([]string{"Polos", "Cahaya", "Gradasi", "Ombak", "Gambar sendiri"}, b.Name):
			tall[b.Bounds.H] = true
		}
	}
	if chosen != 1 || len(tall) != 1 {
		t.Errorf("%d dots chosen; cards of the heights %v", chosen, tall)
	}
	group := func(name string) { // the names are those of the themes above, too
		t.Helper()
		for _, a := range h.tt.AccessAll() {
			if a.Role == ui.RoleRadio && a.Name == name && a.Bounds.W < 50 {
				h.tt.ClickAt(ui.Point{X: a.Bounds.X + a.Bounds.W/2, Y: a.Bounds.Y + a.Bounds.H/2})
				h.settle()
				return
			}
		}
		t.Fatalf("no dot of %q", name)
	}
	group("Mawar")
	if got := h.saved().Backdrop.Mix; got != "rose" {
		t.Fatalf("mixed %q", got)
	}
	if mixed := (drawnFor{Backdrop: h.saved().Backdrop, tint: "sea", dark: true}).paints(); mixed.other == plain.other || mixed.own != plain.own {
		t.Errorf("%+v became %+v", plain, mixed)
	}
	group("Tanpa campuran")
	if got := h.saved().Backdrop.Mix; got != "" {
		t.Errorf("still %q", got)
	}
}

// A picture takes the colors its user asks for, and texts can be read on it
// whatever they are.
func TestColorsOfThePicture(t *testing.T) {
	at := func(b settings.Backdrop, c color.RGBA) color.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, 1, 1))
		img.SetRGBA(0, 0, c)
		adjust(img, b)
		return img.RGBAAt(0, 0)
	}
	red := color.RGBA{200, 60, 50, 255}
	if c := at(settings.Backdrop{}, red); c != red {
		t.Errorf("untouched it is %v", c)
	}
	if c := at(settings.Backdrop{Sat: -100}, red); max(c.R, c.G, c.B)-min(c.R, c.G, c.B) > 2 {
		t.Errorf("without color it is %v", c)
	}
	if c := at(settings.Backdrop{Hue: 180}, red); c.R >= c.G || c.R >= c.B {
		t.Errorf("turned round it is %v", c)
	}
	if c := at(settings.Backdrop{Light: 50}, red); c.R <= red.R || c.G <= red.G {
		t.Errorf("brighter it is %v", c)
	}
	if a, b := at(settings.Backdrop{Contrast: 60}, color.RGBA{200, 200, 200, 255}), at(settings.Backdrop{Contrast: 60}, color.RGBA{60, 60, 60, 255}); a.R <= 200 || b.R >= 60 {
		t.Errorf("with contrast %v and %v", a, b)
	}
	own := loudPicture(200, 300)
	for _, b := range []settings.Backdrop{{Light: 100, Contrast: 100, Sat: 100}, {Light: -100, Contrast: -100}, {Hue: 120, Sat: 100, Light: 60}} {
		b.Kind, b.Clear = settings.BackdropPicture, 100
		for i, dark := range []bool{false, true} {
			w := drawnFor{Backdrop: b, tint: "sea", dark: dark, tall: true}
			c, _ := w.colors()
			text := rgbOf(c.text[i])
			img := drawBackdrop(w, own)
			for k := 0; k < len(img.Pix); k += 4 * 97 {
				p := rgb{float64(img.Pix[k]), float64(img.Pix[k+1]), float64(img.Pix[k+2])}
				if r := readable(p, text); r < 4.5 {
					t.Fatalf("%+v, dark %v: %.2f:1", b, dark, r)
				}
			}
		}
	}
}
