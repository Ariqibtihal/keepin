package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"keepin.my.id/desktop/internal/settings"
)

// Glass (Settings > Appearance > Glass) lets the background through the cards of
// the pages and the navigation. What opens over a page, as a menu, a dialog or a
// sheet, stays whole, for texts lie below it, and so do fields. A text can be
// read on glass as on what it is made of: on the card's own color, and on each
// pixel of a backdrop (legible).

// How much of its own color glass keeps.
const (
	paneShare = 0.52
	navShare  = 0.46
	fillShare = 0.60 // the quiet fills on a card
)

// WithGlass gives t the edges of glass, by which its views know it (glassy).
func WithGlass(t *ui.Theme) *ui.Theme {
	if t.Border = s.RGBA(0, 0, 0, 0.11); t.Dark {
		t.Border = s.RGBA(255, 255, 255, 0.13)
	}
	return t
}

func glassy(t *ui.Theme) bool { return t.Border.A != 255 }

// throughGlass is of as it is, or share of it in glass.
func throughGlass(of func() s.Color, share float32) func() s.Color {
	c := ui.Current()
	return func() s.Color {
		if color := of(); glassy(c.Theme()) {
			return color.Alpha(share)
		} else {
			return color
		}
	}
}

// Pane is what a card of a page is made of: its fill, and the light on the upper
// edge of glass. Call it as the view is made.
func Pane() s.Attr {
	c := ui.Current()
	return s.Dynamic(func() s.Attr {
		t := c.Theme()
		if !glassy(t) {
			return s.Background(s.Palette.Surface)
		}
		light := s.RGBA(255, 255, 255, 0.55)
		if t.Dark {
			light = s.RGBA(255, 255, 255, 0.10)
		}
		return s.Of(s.Background(t.Surface.Alpha(paneShare)), s.Shadow(s.BoxShadow{Y: 1, Color: light, Inset: true}))
	})
}

// NavFill is the fill of a navigation bar whose own is color.
func NavFill(color func(*ui.Theme) s.Color) func() s.Color {
	c := ui.Current()
	return throughGlass(func() s.Color { return color(c.Theme()) }, navShare)
}

// glassBlur is how blurred a picture is at first behind glass.
const glassBlur = 40

// SetGlass turns glass on or off. It needs something behind it: a glow that
// moves where there was nothing, and of a sharp picture a softer one.
func SetGlass(st *settings.Settings, on bool) {
	if st.Glass = on; !on {
		return
	}
	switch b := &st.Backdrop; {
	case b.Kind == settings.BackdropNone:
		*b = settings.Backdrop{Kind: settings.BackdropGlow, Clear: 90, Moves: true}
	case b.Kind == settings.BackdropPicture && b.Blur < glassBlur:
		b.Blur = glassBlur
	}
}
