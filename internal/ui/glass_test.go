package ui

import (
	"fmt"
	"image"
	"math"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"keepin.my.id/desktop/internal/pictures"
	"keepin.my.id/desktop/internal/settings"
)

// readable is the contrast of two colors, by WCAG.
func readable(a, b rgb) float64 {
	x, y := a.luminance(), b.luminance()
	return (math.Max(x, y) + 0.05) / (math.Min(x, y) + 0.05)
}

// Texts can be read on whatever a moving backdrop shows, between two of its
// frames too, and through glass, in every theme.
func TestMovingBackdropsAndGlassStayLegible(t *testing.T) {
	t.Parallel()
	mixes := []string{"", "chili", "neon", "turmeric", "candy", "sea"}
	for _, tint := range append(settings.Tints(), "own:60:100", "own:240:100", hueTint(120)) {
		for i, dark := range []bool{false, true} {
			c := colorsOf(tint)
			bg, surface, nav := rgbOf(c.background[i]), rgbOf(c.surface[i]), rgbOf(c.nav[i])
			neutral, chosen := rgbOf(c.neutralBg[i]), rgbOf(c.chosenRow[i])
			texts, lit := []rgb{rgbOf(c.text[i]), rgbOf(c.muted[i])}, surface
			if dark {
				lit = surface.mix(rgb{255, 255, 255}, sheen)
			}
			look := func(what string, p rgb) {
				pane := p.mix(surface, paneShare)
				for on, at := range map[string]rgb{"the page": p, "a card": pane, "a solid card": surface, "the lit end of a solid card": lit, "the lit end of a faint card": p.mix(lit, 0.25), "the lit end of a card": p.mix(lit, paneShare), "the navigation": p.mix(nav, navShare), "a bar": p.mix(bg, navShare),
					"a tag": pane.mix(neutral, fillShare), "a row": pane.mix(chosen, fillShare)} {
					for _, fg := range texts {
						if r := readable(at, fg); r < 4.5 {
							t.Fatalf("%s of %q, dark %v, on %s: %.2f:1", what, tint, dark, on, r)
						}
					}
				}
			}
			at := func(img *image.RGBA, k int) rgb {
				return rgb{float64(img.Pix[k]), float64(img.Pix[k+1]), float64(img.Pix[k+2])}
			}
			w := drawnFor{Backdrop: settings.Backdrop{Clear: 100, Moves: true, Mix: mixes[len(tint)%len(mixes)], Force: len(tint) % 2 * 100}, tint: tint, dark: dark, tall: true}
			for _, kind := range []string{settings.BackdropGlow, settings.BackdropFade} {
				var before *image.RGBA
				for n := 0; n <= moveFrames; n += 4 {
					w.Kind, w.turn = kind, float64(n)/moveFrames
					img := drawBackdrop(w, nil)
					for k := 0; k < len(img.Pix); k += 4 * 211 {
						look(kind, at(img, k))
						if before != nil {
							look(kind+" on its way", at(before, k).mix(at(img, k), 0.5))
						}
					}
					before = img
				}
			}
			w.Kind = settings.BackdropWaves
			waves := waveColors(w)
			for n := range 2*waveCount + 1 {
				look("waves", at(waves, 4*n))
				for k := range n {
					look("the edge of a wave", at(waves, 4*k).mix(at(waves, 4*n), 0.5))
				}
			}
		}
	}
}

// Nothing of the window is ever left bare, however long it moves.
func TestMovingBackdropCovers(t *testing.T) {
	for sec := 0.0; sec < 3600; sec += 0.7 {
		d := time.Duration(sec * float64(time.Second))
		for _, force := range []int{-100, 0, 100} {
			v := shapeOf(settings.Backdrop{Force: force})
			x, y := v.drift(d)
			if far := float32(driftRoom*v.force) / 2; x < -far || x > far || y < -far || y > far {
				t.Fatalf("after %v the picture is %.3f, %.3f off", d, x, y)
			}
		}
		for n := range waveCount {
			if x, _ := waveAt(n, d); x < 0 || x > 1 {
				t.Fatalf("after %v wave %d is at %.3f", d, n, x)
			}
		}
		if at, share := between(d, moveFrames); at < 0 || at >= moveFrames || share < 0 || share > 1 {
			t.Fatalf("after %v frame %d, %.3f", d, at, share)
		}
	}
	r := ui.Rect{X: 5, Y: 7, W: 300, H: 500}
	for _, size := range [][2]int{{100, 900}, {900, 100}, {300, 500}} {
		c := covering(ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, size[0], size[1]))), r, 1)
		if c.X > r.X+0.01 || c.Y > r.Y+0.01 || c.X+c.W < r.X+r.W-0.01 || c.Y+c.H < r.Y+r.H-0.01 {
			t.Errorf("%v covers %+v", size, c)
		}
	}
}

// Every kind moves when it is told to, and stands still when it is not, for who
// asks for less motion, and where the processor draws.
func TestBackdropMoves(t *testing.T) {
	defer func(was func(*ui.Painter) bool) { drawnByGPU = was }(drawnByGPU)
	for _, kind := range settings.Backdrops()[1:] {
		for _, c := range []struct{ moves, less, gpu, want bool }{{true, false, true, true}, {false, false, true, false}, {true, true, true, false}, {true, false, false, false}} {
			name := fmt.Sprintf("%s, moves %v, less motion %v, GPU %v", kind, c.moves, c.less, c.gpu)
			drawnByGPU = func(*ui.Painter) bool { return c.gpu }
			tt := ui.NewTester(func() {
				ui.ZStack().Style(fill).Children(func() {
					BackdropLayer(BackdropOptions{Kind: func() settings.Backdrop { return settings.Backdrop{Kind: kind, Clear: 100, Moves: c.moves} },
						Tint: func(bool) string { return "candy" }, Version: func() int { return 0 }, Picture: func() []byte { return testPicture() }})
				})
			}, 200, 300)
			tt.SetReduceMotion(c.less)
			plain := tt.Image()
			var first *image.RGBA
			for end := time.Now().Add(10 * time.Second); first == nil && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
				if tt.Frame(); differ(plain, tt.Image()) > 1000 {
					first = tt.Image()
				}
			}
			if first == nil {
				t.Fatalf("%s: nothing shows", name)
			}
			for range 100 {
				tt.Advance(100 * time.Millisecond)
			}
			if n := differ(first, tt.Image()); (n > 1000) != c.want {
				t.Errorf("%s: %d pixels changed in ten seconds", name, n)
			}
			tt.Close()
		}
	}
}

// However high and close together a user has the waves, they hide what is behind
// them from one side of the page to the other.
func TestWavesOfEveryShapeCover(t *testing.T) {
	defer func(was func(*ui.Painter) bool) { drawnByGPU = was }(drawnByGPU)
	drawnByGPU = func(*ui.Painter) bool { return true }
	for _, size := range [][2]float32{{200, 420}, {600, 300}} {
		for _, force := range []int{-100, 0, 100} {
			for _, often := range []int{-100, 0, 40, 100} {
				b := settings.Backdrop{Kind: settings.BackdropWaves, Clear: 100, Moves: true, Force: force, Often: often, Speed: 100}
				tt := ui.NewTester(func() {
					ui.ZStack().Style(fill).Children(func() {
						BackdropLayer(BackdropOptions{Kind: func() settings.Backdrop { return b }, Tint: func(bool) string { return "candy" }, Version: func() int { return 0 }})
					})
				}, size[0], size[1])
				plain := tt.Image()
				for end := time.Now().Add(10 * time.Second); differ(plain, tt.Image()) < 1000; time.Sleep(5 * time.Millisecond) {
					if tt.Frame(); time.Now().After(end) {
						t.Fatal("nothing shows")
					}
				}
				back := waveColors(drawnFor{Backdrop: b, tint: "candy"}).RGBAAt(0, 0)
				for range 12 {
					for range 30 {
						tt.Advance(100 * time.Millisecond)
					}
					img, bare := tt.Image(), 0
					for y := img.Rect.Dy() * 45 / 100; y < img.Rect.Dy(); y++ {
						for x := range img.Rect.Dx() {
							if c := img.RGBAAt(x, y); near(c.R, back.R) && near(c.G, back.G) && near(c.B, back.B) {
								bare++
							}
						}
					}
					if bare > 0 {
						t.Fatalf("%v, force %d, often %d: %d pixels are bare", size, force, often, bare)
					}
				}
				tt.Close()
			}
		}
	}
}

func near(a, b uint8) bool { return max(a, b)-min(a, b) <= 1 }

// Told to, it moves on while the user does nothing, and as fast as it is told.
func TestBackdropMovesOnAndFaster(t *testing.T) {
	defer func(was func(*ui.Painter) bool) { drawnByGPU = was }(drawnByGPU)
	drawnByGPU = func(*ui.Painter) bool { return true }
	b := ui.NewSignal(settings.Backdrop{Kind: settings.BackdropWaves, Clear: 100, Moves: true})
	tt := ui.NewTester(func() {
		ui.ZStack().Style(fill).Children(func() {
			BackdropLayer(BackdropOptions{Kind: b.Get, Tint: func(bool) string { return "candy" }, Version: func() int { return 0 }, Stir: &Stirrer{}})
		})
	}, 200, 300)
	defer tt.Close()
	pass := func(d time.Duration) *image.RGBA {
		for ; d > 0; d -= 50 * time.Millisecond {
			tt.Advance(50 * time.Millisecond)
		}
		return tt.Image()
	}
	plain := tt.Image()
	for end := time.Now().Add(10 * time.Second); differ(plain, tt.Image()) < 1000; time.Sleep(5 * time.Millisecond) {
		if tt.Frame(); time.Now().After(end) {
			t.Fatal("nothing shows")
		}
	}
	still := pass(stirFor + 8*easeTo)
	if n := differ(still, pass(2*time.Second)); n > 0 {
		t.Fatalf("%d pixels changed at rest", n)
	}
	how := func(speed int) int {
		b.Set(settings.Backdrop{Kind: settings.BackdropWaves, Clear: 100, Moves: true, Always: true, Speed: speed})
		from := pass(20 * time.Second)
		return differ(from, pass(500*time.Millisecond))
	}
	slow, plainly, fast := how(-100), how(0), how(100)
	if slow >= plainly || plainly >= fast || plainly < 20 {
		t.Errorf("in half a second %d, %d and %d pixels changed", slow, plainly, fast)
	}
}

// It moves on for a while after the user did something, comes to rest without
// a jolt, asks for no frame from then on, and sets off again.
func TestBackdropComesToRest(t *testing.T) {
	defer func(was func(*ui.Painter) bool) { drawnByGPU = was }(drawnByGPU)
	paints := 0
	drawnByGPU = func(*ui.Painter) bool { paints++; return true }
	stir := &Stirrer{}
	tt := ui.NewTester(func() {
		ui.ZStack().Style(fill).Children(func() {
			BackdropLayer(BackdropOptions{Kind: func() settings.Backdrop {
				return settings.Backdrop{Kind: settings.BackdropWaves, Clear: 100, Moves: true}
			}, Tint: func(bool) string { return "candy" }, Version: func() int { return 0 }, Stir: stir})
		})
	}, 200, 300)
	defer tt.Close()
	for end := time.Now().Add(10 * time.Second); paints == 0; time.Sleep(5 * time.Millisecond) {
		if tt.Frame(); time.Now().After(end) {
			t.Fatal("nothing shows")
		}
	}
	pass := func(d time.Duration) (*image.RGBA, int) {
		before := paints
		for ; d > 0; d -= 16 * time.Millisecond {
			tt.Advance(16 * time.Millisecond)
		}
		return tt.Image(), paints - before
	}
	if _, n := pass(2 * time.Second); n < 100 {
		t.Errorf("%d paintings in two seconds of use", n)
	}
	a, _ := pass(stirFor + 6*easeTo)
	b, n := pass(20 * time.Second)
	if n > 0 || differ(a, b) > 0 {
		t.Errorf("at rest it was painted %d times, %d pixels changed", n, differ(a, b))
	}
	stir.Stir()
	if c, n := pass(3 * time.Second); n < 150 || differ(b, c) < 100 {
		t.Errorf("stirred it was painted %d times, %d pixels changed", n, differ(b, c))
	}
}

// A rest holds it where it is, and it goes on from there.
func TestBackdropRests(t *testing.T) {
	defer func(was func(*ui.Painter) bool) { drawnByGPU = was }(drawnByGPU)
	drawnByGPU = func(*ui.Painter) bool { return true }
	rest := ui.NewSignal(false)
	tt := ui.NewTester(func() {
		ui.ZStack().Style(fill).Children(func() {
			BackdropLayer(BackdropOptions{Kind: func() settings.Backdrop {
				return settings.Backdrop{Kind: settings.BackdropWaves, Clear: 100, Moves: true}
			}, Tint: func(bool) string { return "candy" }, Version: func() int { return 0 }, Rest: rest.Get})
		})
	}, 200, 300)
	defer tt.Close()
	pass := func(d time.Duration) *image.RGBA {
		for ; d > 0; d -= 50 * time.Millisecond {
			tt.Advance(50 * time.Millisecond)
		}
		return tt.Image()
	}
	plain := tt.Image()
	for end := time.Now().Add(10 * time.Second); differ(plain, tt.Image()) < 1000; time.Sleep(5 * time.Millisecond) {
		if tt.Frame(); time.Now().After(end) {
			t.Fatal("nothing shows")
		}
	}
	a, b := pass(time.Second), pass(3*time.Second)
	if differ(a, b) < 100 {
		t.Fatal("it does not move")
	}
	rest.Set(true)
	b = pass(200 * time.Millisecond)
	if c := pass(20 * time.Second); differ(b, c) > 0 {
		t.Errorf("%d pixels changed at rest", differ(b, c))
	}
	rest.Set(false)
	if c := pass(100 * time.Millisecond); differ(b, c) > 3000 {
		t.Errorf("it jumped: %d pixels", differ(b, c))
	}
	if c := pass(3 * time.Second); differ(b, c) < 100 {
		t.Error("it does not go on")
	}
}

func testPicture() []byte { b, _ := KeepBackdrop(pictures.Encode(loudPicture(300, 300))); return b }

func differ(a, b *image.RGBA) int {
	n := 0
	for k := 0; k < len(a.Pix); k += 4 {
		if a.Pix[k] != b.Pix[k] || a.Pix[k+1] != b.Pix[k+1] || a.Pix[k+2] != b.Pix[k+2] {
			n++
		}
	}
	return n
}

// Glass has something behind it, keeps what the user chose, and is saved.
func TestChooseGlass(t *testing.T) {
	h := lookHarness(t, settings.Defaults(), nil)
	flip := func() { // it moves from then on, so nothing settles
		t.Helper()
		if err := h.tt.Click("Glaze"); err != nil {
			t.Fatal(err)
		}
		h.moment()
	}
	solid := h.app.m.ctx.Theme().Border
	flip()
	if st := h.saved(); !st.Glass || st.Backdrop.Kind != settings.BackdropGlow || !st.Backdrop.Moves {
		t.Fatalf("glass: %v on %+v", st.Glass, st.Backdrop)
	}
	if !glassy(h.app.m.ctx.Theme()) {
		t.Fatal("the theme is not of glass")
	}
	flip()
	if st := h.saved(); st.Glass || st.Backdrop.Kind != settings.BackdropGlow || h.app.m.ctx.Theme().Border != solid {
		t.Fatalf("no glass: %v on %+v", st.Glass, st.Backdrop)
	}
	st := settings.Settings{Backdrop: settings.Backdrop{Kind: settings.BackdropWaves, Clear: 30}}
	if SetGlass(&st, true); st.Backdrop != (settings.Backdrop{Kind: settings.BackdropWaves, Clear: 30}) {
		t.Errorf("waves became %+v", st.Backdrop)
	}
	st.Backdrop = settings.Backdrop{Kind: settings.BackdropPicture, Clear: 60}
	if SetGlass(&st, true); st.Backdrop.Blur != 0 || st.Backdrop.Clear != 60 {
		t.Errorf("behind glass a picture is %+v", st.Backdrop)
	}
}

// A menu that opens over a page is whole, in glass too.
func TestGlassLeavesWhatOpensWhole(t *testing.T) {
	for _, dark := range []bool{false, true} {
		th := WithGlass(Theme("sea", dark))
		for name, c := range map[string]uint8{"surface": th.Surface.A, "background": th.Background.A, "pressed": th.SurfacePressed.A} {
			if c != 255 {
				t.Errorf("%s, dark %v: alpha %d", name, dark, c)
			}
		}
		if glassy(Theme("sea", dark)) {
			t.Error("every theme is of glass")
		}
	}
}

// Pictures of glass; KEEPIN_SHOTS names the folder.
func TestGlassShots(t *testing.T) {
	if os.Getenv("KEEPIN_SHOTS") == "" {
		t.Skip("set KEEPIN_SHOTS to a folder")
	}
	for _, c := range []struct{ name, theme, tint, kind string }{{"dark", settings.ThemeDark, "indigo", ""}, {"light", settings.ThemeLight, "reef", settings.BackdropWaves}} {
		st := settings.Defaults()
		st.Theme, st.Tint = c.theme, c.tint
		if c.kind != "" {
			st.Backdrop = settings.Backdrop{Kind: c.kind, Clear: 90, Moves: true}
		}
		SetGlass(&st, true)
		h := newP4Harness(t, p4Opts{jobs: picJobs(), hist: p4History(), pics: somePictures(), st: st, w: 1000, h: 720})
		h.search(bunnyURL)
		h.until("result", func() bool { return h.tt.HasText("1920 × 1080") })
		h.moment()
		h.shot("kaca-" + c.name)
	}
}

// moment lets what is drawn off the window's thread arrive. What moves never
// settles.
func (h *harness) moment() {
	for range 60 {
		h.tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
}
