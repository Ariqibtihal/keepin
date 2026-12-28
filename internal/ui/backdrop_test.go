package ui

import (
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"keepin.my.id/desktop/internal/pictures"
	"keepin.my.id/desktop/internal/settings"
)

// loudPicture has every hue from black to white: nothing is harder to read on.
func loudPicture(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if y < h/4 {
				v := uint8(255 * ((x / 8) % 2))
				img.SetRGBA(x, y, color.RGBA{v, v, v, 255})
				continue
			}
			img.SetRGBA(x, y, color.RGBA{uint8(255 * x / w), uint8(255 * y / h), uint8(255 * (w - x) / w), 255})
		}
	}
	return img
}

// Texts can be read on every pixel of every backdrop, in every theme.
func TestBackdropsStayLegible(t *testing.T) {
	t.Parallel()
	loud := loudPicture(160, 160)
	for _, tint := range append(settings.Tints(), "own:60:100", "own:240:100", hueTint(120)) {
		for i, dark := range []bool{false, true} {
			c := colorsOf(tint)
			texts := map[string]rgb{"text": rgbOf(c.text[i]), "muted": rgbOf(c.muted[i]), "error": rgbOf(colError[i])}
			for _, kind := range settings.Backdrops()[1:] {
				img := drawBackdrop(drawnFor{Backdrop: settings.Backdrop{Kind: kind, Clear: 100}, tint: tint, dark: dark, tall: true}, loud)
				worst, same := map[string]float64{}, true
				bg := rgbOf(c.background[i])
				for k := 0; k < len(img.Pix); k += 4 * 37 {
					p := rgb{float64(img.Pix[k]), float64(img.Pix[k+1]), float64(img.Pix[k+2])}
					same = same && math.Abs(p[0]-bg[0])+math.Abs(p[1]-bg[1])+math.Abs(p[2]-bg[2]) < 6
					l := p.luminance()
					for name, fg := range texts {
						f := fg.luminance()
						r := (math.Max(l, f) + 0.05) / (math.Min(l, f) + 0.05)
						if worst[name] == 0 || r < worst[name] {
							worst[name] = r
						}
					}
				}
				for name, r := range worst {
					if r < 4.5 {
						t.Errorf("%s on %s of %q, dark %v: %.2f:1", name, kind, tint, dark, r)
					}
				}
				if same {
					t.Errorf("%s of %q, dark %v, shows nothing", kind, tint, dark)
				}
			}
		}
	}
}

func TestKeepBackdrop(t *testing.T) {
	kept, err := KeepBackdrop(pictures.Encode(loudPicture(1600, 400)))
	if err != nil {
		t.Fatal(err)
	}
	img, err := pictures.Decode(kept)
	if err != nil || img.Bounds().Dx() != BackdropSide {
		t.Fatalf("%v, %v", img, err)
	}
	if _, err := KeepBackdrop([]byte("no picture")); err == nil {
		t.Error("anything is taken for a picture")
	}
}

// The layer follows what is chosen, and shows none while it has none for the
// colors in use.
func TestBackdropLayer(t *testing.T) {
	b, tint := ui.NewSignal(settings.Backdrop{}), ui.NewSignal("sea")
	reads := 0
	tt := ui.NewTester(func() {
		ui.ZStack().Style(fill).Children(func() {
			BackdropLayer(BackdropOptions{Kind: b.Get, Tint: func(bool) string { return tint.Get() }, Version: func() int { return 0 },
				Picture: func() []byte { reads++; return pictures.Encode(loudPicture(300, 300)) }})
		})
	}, 200, 300)
	defer tt.Close()
	at := func() color.RGBA { tt.Frame(); return tt.Image().RGBAAt(5, 5) }
	none := at()
	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatal("no " + what)
	}
	b.Set(settings.Backdrop{Kind: settings.BackdropGlow, Clear: 100})
	wait("glow", func() bool { return at() != none })
	glow := at()
	tint.Set("chili")
	wait("glow in other colors", func() bool { c := at(); return c != none && c != glow })
	b.Set(settings.Backdrop{Kind: settings.BackdropPicture, Clear: 100, Blur: 20})
	chili := at()
	wait("picture", func() bool { return at() != chili && reads == 1 })
	b.Set(settings.Backdrop{})
	wait("nothing", func() bool { return at() == none })
}
