package ui

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"keepin.my.id/desktop/internal/settings"
)

// fakeBackdrop keeps the user's picture in memory.
type fakeBackdrop struct {
	data []byte
	err  error
}

func (f *fakeBackdrop) Get() []byte { return f.data }
func (f *fakeBackdrop) Put(data []byte) error {
	if f.err == nil {
		f.data = data
	}
	return f.err
}

func lookHarness(t *testing.T, st settings.Settings, edit func(*Deps)) *harness {
	h := newP4Harness(t, p4Opts{st: st, w: 960, h: 2600, edit: func(d *Deps) {
		if _, err := d.Settings.Update(func(s *settings.Settings) { s.Tint, s.Theme = st.Tint, st.Theme }); err != nil {
			t.Fatal(err)
		}
		if edit != nil {
			edit(d)
		}
	}})
	h.tt.Key(ui.Cmd, ui.KeyComma)
	h.until("settings", func() bool { return h.tt.HasText("Latar belakang") })
	return h
}

// pick chooses a card of a chooser, or a segment.
func (h *harness) pick(name string) {
	h.t.Helper()
	if err := h.tt.Click(name); err != nil {
		h.t.Fatalf("%s: %v", name, err)
	}
	h.settle()
}

func (h *harness) saved() settings.Settings {
	h.t.Helper()
	st, err := h.store.Load()
	if err != nil {
		h.t.Fatal(err)
	}
	return st
}

// Each card of the colors dresses the window at once and is kept.
func TestChooseTint(t *testing.T) {
	h := lookHarness(t, settings.Defaults(), nil)
	for _, tint := range []string{settings.TintSea, "neon", "coffee", settings.TintKeepin} {
		h.pick(TintName("id", tint))
		h.shows(tint)
		if got := h.saved().Tint; got != tint {
			t.Errorf("chose %q, kept %q", tint, got)
		}
	}
	if h.has("Warna") {
		t.Error("the sliders show without colors of one's own")
	}
	h.pick("Warna sendiri")
	h.shows(firstOwn)
	h.until("sliders", func() bool { return h.has("Warna") && h.has("Kekuatan") })
	line, ok := h.tt.AccessByRole(ui.RoleSlider, "Warna")
	if !ok {
		t.Fatal("no slider of the hue")
	}
	h.tt.ClickAt(ui.Point{X: line.Bounds.X + line.Bounds.W/4, Y: line.Bounds.Y + line.Bounds.H/2})
	h.until("a mix kept", func() bool { hue, _, ok := settings.ReadOwnTint(h.saved().Tint); return ok && hue < 120 })
	hue, _, _ := settings.ReadOwnTint(h.saved().Tint)
	h.tt.Key(0, ui.KeyRight)
	mix := settings.OwnTint(hue+5, 60)
	h.until("the next mix kept", func() bool { return h.saved().Tint == mix })
	h.shows(mix)
	// The mix stays where it was after a look at another.
	h.pick("Hutan")
	h.pick("Warna sendiri")
	h.shows(mix)
}

// The dark takes colors of its own, chosen apart, and gives them back.
func TestChooseTintOfTheDark(t *testing.T) {
	st := settings.Defaults()
	st.Tint, st.Theme = settings.TintSea, settings.ThemeLight
	h := lookHarness(t, st, nil)
	const own = "Warna lain saat gelap"
	h.pick(own)
	if got := h.saved(); got.DarkTint() != settings.TintSea || got.TintDark == "" {
		t.Fatalf("at first: %+v", got)
	}
	inDark := func() {
		t.Helper()
		// The theme's own choice has the same words, and stands first.
		var at []ui.Rect
		for _, i := range h.tt.AccessAll() {
			if i.Name == "Gelap" && i.Role == ui.RoleRadio {
				at = append(at, i.Bounds)
			}
		}
		if len(at) != 2 {
			t.Fatalf("%d choices of the dark", len(at))
		}
		h.tt.ClickAt(ui.Point{X: at[1].X + at[1].W/2, Y: at[1].Y + at[1].H/2})
		h.settle()
	}
	inDark()
	h.pick("Cabai")
	if got := h.saved(); got.Tint != settings.TintSea || got.DarkTint() != "chili" {
		t.Fatalf("kept %q and %q in the dark, theme %q", got.Tint, got.TintDark, got.Theme)
	}
	h.shows(settings.TintSea) // the window is light
	h.shot("look-dark-apart")
	h.app.m.theme.Set(settings.ThemeDark)
	h.until("the dark's colors", func() bool {
		th := h.app.m.ctx.Theme()
		return th.Dark && th.Accent == Theme("chili", true).Accent
	})
	h.pick("Keepin") // back to Keepin's own, which is not "none"
	if got := h.saved(); got.TintDark == "" || got.DarkTint() != settings.TintKeepin {
		t.Fatalf("Keepin's own for the dark: %+v", got)
	}
	h.pick(own)
	if got := h.saved(); got.TintDark != "" || got.DarkTint() != settings.TintSea {
		t.Fatalf("after: %+v", got)
	}
}

// What cannot be saved leaves the cards as they were.
func TestLookNotSaved(t *testing.T) {
	h := lookHarness(t, settings.Defaults(), nil)
	h.pick("Laut")
	if err := os.Remove(h.store.Path); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(h.store.Path, "in the way"), 0o700); err != nil {
		t.Fatal(err)
	}
	h.pick("Hutan")
	h.shows(settings.TintSea)
	h.pick("Warna lain saat gelap")
	if h.tt.Checked("Warna lain saat gelap") {
		t.Error("the switch stays on")
	}
}

func TestChooseBackdrop(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "libur.png")
	img := image.NewRGBA(image.Rect(0, 0, 300, 200))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	for x := range 300 {
		for y := range 100 {
			img.Set(x, y, color.RGBA{20, 90, 200, 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	path, asked, fail := "", 0, error(nil)
	kept := &fakeBackdrop{}
	h := lookHarness(t, settings.Defaults(), func(d *Deps) {
		d.Backdrop = kept
		d.ChoosePicture = func() (string, error) { asked++; return path, fail }
	})
	if h.has("Opasitas") {
		t.Error("a slider with no background")
	}
	h.pick("Ombak")
	if got := h.saved().Backdrop; got.Kind != settings.BackdropWaves || got.Clear != settings.ClearDefault {
		t.Fatalf("waves: %+v", got)
	}
	h.shot("look-waves")

	// Going back without a picture leaves the waves.
	h.pick("Gambar sendiri")
	h.until("asked", func() bool { return asked == 1 })
	h.settle()
	if got := h.saved().Backdrop.Kind; got != settings.BackdropWaves {
		t.Fatalf("nothing chosen: %q", got)
	}
	// So does one that cannot be kept, or read.
	path, kept.err = file, errors.New("full")
	h.pick("Gambar sendiri")
	h.until("told", func() bool { return h.app.m.saveErr.Peek() != "" })
	kept.err, path = nil, filepath.Join(dir, "none.png")
	h.app.m.saveErr.Set("")
	h.pick("Gambar sendiri")
	h.until("told again", func() bool { return h.app.m.saveErr.Peek() != "" })
	if got := h.saved().Backdrop.Kind; got != settings.BackdropWaves || kept.data != nil {
		t.Fatalf("a failure: %q, %d bytes", got, len(kept.data))
	}

	path = file
	h.pick("Gambar sendiri")
	h.until("the picture", func() bool { return h.saved().Backdrop.Kind == settings.BackdropPicture })
	h.until("another button", func() bool { return h.has("Ganti gambar") })
	h.settle()
	h.shot("look-picture")
	if len(kept.data) == 0 {
		t.Fatal("not kept")
	}
	// Chosen once, it comes back without a question.
	h.pick("Polos")
	if got := h.saved().Backdrop; got != (settings.Backdrop{}) {
		t.Fatalf("plain: %+v", got)
	}
	n := asked
	h.pick("Gambar sendiri")
	if got := h.saved().Backdrop.Kind; got != settings.BackdropPicture || asked != n {
		t.Fatalf("again: %q, asked %d more", got, asked-n)
	}
	h.pick("Ganti gambar")
	if asked != n+1 {
		t.Error("no question for another picture")
	}
}

// A device that offers no picture has no card for it.
func TestBackdropWithoutPictures(t *testing.T) {
	h := lookHarness(t, settings.Defaults(), nil)
	if h.has("Gambar sendiri") || !h.has("Ombak") {
		t.Error("the wrong backgrounds")
	}
}

// A color of one's own goes from white, on the dark, to full, and its button
// can be read all the way.
func TestOwnColorsGoToWhite(t *testing.T) {
	if p := ownColors(200, 0).primary; p[1] != "#FFFFFF" || rgbOf(p[0]).luminance() > 0.02 {
		t.Errorf("without strength %v", p)
	}
	for hue := 0; hue < 360; hue += 15 {
		for strength := 0; strength <= 100; strength += 10 {
			c := ownColors(hue, strength)
			for i := range 2 {
				if r := readable(rgbOf(c.primary[i]), rgbOf(c.onPrimary[i])); r < 4.5 {
					t.Errorf("hue %d, strength %d, side %d: %.2f:1", hue, strength, i, r)
				}
			}
		}
	}
}

// A switch that is on can be told from its track where the color of one's own is
// white, and is a switch to who hears the window.
func TestSwitchOnWhite(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, tint := range []string{"own:200:0", "sea"} {
			on := ui.NewSignal(true)
			tt := ui.NewTesterWith(func() {
				ui.Current().SetThemes(Theme(tint, false), Theme(tint, true))
				toggle(on).Label("Lampu")
			}, 100, 60, ui.TesterOptions{Dark: dark})
			tt.Advance(time.Second)
			sw, ok := tt.AccessByRole(ui.RoleSwitch, "Lampu")
			if !ok || !sw.Checked {
				t.Fatalf("no switch: %+v", sw)
			}
			img, y := tt.Image(), int(sw.Bounds.Y+sw.Bounds.H/2)
			at := func(x float32) rgb {
				c := img.RGBAAt(int(sw.Bounds.X+x), y)
				return rgb{float64(c.R), float64(c.G), float64(c.B)}
			}
			if r := readable(at(26), at(6)); r < 1.8 {
				t.Errorf("%s, dark %v: the knob stands out %.2f:1", tint, dark, r)
			}
			if err := tt.Click("Lampu"); err != nil || on.Peek() {
				t.Errorf("a click does not turn it: %v", err)
			}
			tt.Close()
		}
	}
}
