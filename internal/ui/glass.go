package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"keepin.my.id/desktop/internal/settings"
)

// Glass (Settings > Appearance > Glaze) lets the background through the cards of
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

// sheen is how much light the upper end of a card of glass has in the dark.
const sheen = 0.06

// Pane is what a card of a page is made of; the card has a border one wide. Glass
// is a color lit from above, with light running along its rim, and no blur of
// what lies behind, which would cost a phone several times the frame: a backdrop
// is soft already. Call it as the view is made.
func Pane() s.Attr {
	c := ui.Current()
	return s.Dynamic(func() s.Attr {
		if t := c.Theme(); glassy(t) {
			return pane(t, paneShare)
		}
		return s.Background(s.Palette.Surface)
	})
}

// RowPane is the card behind a download in a list, as solid as percent says. It
// is there in glass only, and with 0 not at all: the row lies on the page then.
func RowPane(percent func() int) s.Attr {
	c := ui.Current()
	return s.Dynamic(func() s.Attr {
		t, n := c.Theme(), percent()
		if !glassy(t) || n <= 0 {
			return s.Of()
		}
		return s.Of(pane(t, float32(min(n, 100))/100), s.Radius(18), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.PaddingLeft(10), s.PaddingRight(2))
	})
}

// pane is glass that keeps share of its own color.
func pane(t *ui.Theme, share float32) s.Attr {
	white := func(a float32) s.Color { return s.RGBA(255, 255, 255, a) }
	lit, rim := t.Surface, []ui.GradientStop{{Color: white(0.95), At: 0}, {Color: s.RGBA(0, 0, 0, 0.10), At: 0.4}, {Color: s.RGBA(0, 0, 0, 0.07), At: 0.7}, {Color: white(0.85), At: 1}}
	if t.Dark {
		lit = lit.Mix(s.Hex("#FFFFFF"), sheen)
		rim = []ui.GradientStop{{Color: white(0.46), At: 0}, {Color: white(0.10), At: 0.35}, {Color: white(0.06), At: 0.7}, {Color: white(0.28), At: 1}}
	}
	return s.Of(ui.GradientFill(ui.LinearGradient{Angle: 180, From: lit.Alpha(share), To: t.Surface.Alpha(share)}),
		ui.BorderGradient(ui.LinearGradient{Angle: 145, Stops: rim}))
}

// Glassy reports whether the window's theme is of glass. It is followed.
func Glassy() func() bool {
	c := ui.Current()
	return func() bool { return glassy(c.Theme()) }
}

// NavFill is the fill of a navigation bar whose own is color.
func NavFill(color func(*ui.Theme) s.Color) func() s.Color {
	c := ui.Current()
	return throughGlass(func() s.Color { return color(c.Theme()) }, navShare)
}

// SetGlass turns glass on or off. It needs something behind it: a glow that
// moves where there was nothing.
func SetGlass(st *settings.Settings, on bool) {
	if st.Glass = on; on && st.Backdrop.Kind == settings.BackdropNone {
		st.Backdrop = settings.Backdrop{Kind: settings.BackdropGlow, Clear: 90, Moves: true}
	}
}
