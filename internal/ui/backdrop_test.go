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
			for _, kind := range settings.Backdrops()[1:] {
				texts := map[string]rgb{"text": rgbOf(c.text[i]), "muted": rgbOf(c.muted[i]), "error": rgbOf(colError[i])}
				if kind == settings.BackdropPicture { // errors show on cards and banners
					texts = map[string]rgb{"text": rgbOf(c.text[i]), "muted": rgbOf(c.text[i]).mix(rgbOf(c.muted[i]), photoMuted)}
				}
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
	kept, err := KeepBackdrop(pictures.Encode(loudPicture(2400, 600)))
	if err != nil {
		t.Fatal(err)
	}
	img, err := pictures.Decode(kept)
	if err != nil || img.Bounds().Dx() != PictureSide {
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

// A photo is to be seen: its tones keep their order and stay well apart.
func TestPhotoKeepsItsTones(t *testing.T) {
	ramp := image.NewRGBA(image.Rect(0, 0, 256, 1))
	for x := range 256 {
		ramp.SetRGBA(x, 0, color.RGBA{uint8(x), uint8(x), uint8(x), 255})
	}
	for _, tint := range []string{"keepin", "sea", "ink", "neon"} {
		for _, dark := range []bool{false, true} {
			img := drawBackdrop(drawnFor{Backdrop: settings.Backdrop{Kind: settings.BackdropPicture, Clear: 100}, tint: tint, dark: dark}, ramp)
			v := func(x int) int { return int(img.Pix[4*x]) }
			for x := 1; x < 256; x++ {
				if v(x) < v(x-1) {
					t.Fatalf("%s, dark %v: %d is darker than %d", tint, dark, x, x-1)
				}
			}
			// From shadow to light, and between the tones of a face.
			if v(240)-v(15) < 75 || v(200)-v(90) < 25 {
				t.Errorf("%s, dark %v: shadow %d, 90 at %d, 200 at %d, light %d", tint, dark, v(15), v(90), v(200), v(240))
			}
		}
	}
}

// What of a picture shows covers the window, stays inside the picture, and goes
// where it is dragged.
func TestCropOfAPicture(t *testing.T) {
	for _, size := range [][2]int{{1600, 900}, {900, 1600}, {1000, 1000}, {7, 2000}} {
		for _, ratio := range []float64{0.45, 1, 1.6} {
			for _, b := range []settings.Backdrop{{}, {X: -500, Y: -500}, {X: 500, Y: 500, Zoom: 200}, {X: 130, Y: -70, Zoom: 60}} {
				r := cropOf(size[0], size[1], ratio, b)
				if !r.In(image.Rect(0, 0, size[0], size[1])) || r.Empty() {
					t.Fatalf("%v in %v by %+v: %v", size, ratio, b, r)
				}
				if got := float64(r.Dx()) / float64(r.Dy()); size[0] > 100 && math.Abs(got-ratio) > 0.03 {
					t.Errorf("%v in %v by %+v: %v is %.2f", size, ratio, b, r, got)
				}
			}
		}
	}
	left, right := cropOf(1600, 900, 0.5, settings.Backdrop{X: -500}), cropOf(1600, 900, 0.5, settings.Backdrop{X: 500})
	if left.Min.X != 0 || right.Max.X != 1600 {
		t.Errorf("from %v to %v", left, right)
	}
	// Pulled to the right by half of what shows, more of its left is seen.
	if at := dragged(0, 0.5, 1600, 450); at >= 0 || at < -500 {
		t.Errorf("dragged to %v", at)
	}
	if at := dragged(120, 0.5, 450, 450); at != 120 {
		t.Errorf("one that fits went to %v", at)
	}
}
