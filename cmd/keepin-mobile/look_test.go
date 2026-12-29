package main

import (
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"keepin.my.id/desktop/internal/i18n"
	"keepin.my.id/desktop/internal/settings"
	kui "keepin.my.id/desktop/internal/ui"
)

// The colors chosen show on the pages and in Android's own field, the dark's
// apart from the light's.
func TestChooseColors(t *testing.T) {
	p := &fakePhone{}
	a, tt := start(t, t.TempDir(), &fakeEngine{}, p)
	shows(tt, pageSettings, a)
	click(t, tt, "Nuansa")
	settled(t, tt, "Warna sendiri")
	click(t, tt, "Terumbu")
	if got := a.settings.Current().Tint; got != "reef" {
		t.Fatalf("chose the reef: %q", got)
	}
	click(t, tt, "Warna lain saat gelap")
	tt.Advance(time.Second)
	if p := a.settings.Current(); p.TintDark == "" || p.DarkTint() != "reef" {
		t.Fatalf("the dark apart: %+v", p)
	}
	a.set(func(s *settings.Settings) { s.SetDarkTint("neon") })
	tt.Advance(time.Second)
	now := a.ctx.Theme()
	want := map[bool]string{false: "reef", true: "neon"}[now.Dark]
	_, _, light := kui.FieldColors("reef", false)
	_, _, dark := kui.FieldColors("neon", true)
	if now.Accent != kui.Theme(want, now.Dark).Accent || p.texts.Light.Fill != light || p.texts.Dark.Fill != dark {
		t.Errorf("in %v, the field in %s and %s", now.Accent, p.texts.Light.Fill, p.texts.Dark.Fill)
	}
	a.sheet.close()
	tt.Advance(time.Second)
	if !tt.HasText("Terumbu · Neon") {
		t.Errorf("the line of the settings: %q", tt.Texts())
	}
	click(t, tt, "Nuansa")
	settled(t, tt, "Warna sendiri")
	click(t, tt, "Warna sendiri")
	tt.Advance(time.Second)
	a.sheet.close()
	tt.Advance(time.Second)
	if !tt.HasText("Warna sendiri · Neon") {
		t.Errorf("colors of one's own: %q", tt.Texts())
	}
}

func TestChooseBackground(t *testing.T) {
	root := t.TempDir()
	var mu sync.Mutex // the picker answers off the window's thread
	chosen, fail, asked := false, error(nil), 0
	answer := func(ok bool, err error) { mu.Lock(); chosen, fail = ok, err; mu.Unlock() }
	p := &fakePhone{picture: func(to string) (bool, error) {
		mu.Lock()
		defer mu.Unlock()
		asked++
		if chosen || fail != nil {
			if err := os.WriteFile(to, photo(90, 160, 200), 0o600); err != nil {
				return false, err
			}
		}
		return chosen, fail
	}}
	a, tt := start(t, root, &fakeEngine{}, p)
	shows(tt, pageSettings, a)
	kind := func() string { return a.settings.Current().Backdrop.Kind }
	click(t, tt, "Latar belakang")
	settled(t, tt, "Gambar sendiri")
	click(t, tt, "Ombak")
	if kind() != settings.BackdropWaves {
		t.Fatalf("chose waves: %q", kind())
	}
	tt.Advance(time.Second)

	click(t, tt, "Gambar sendiri") // and back out of Android's picker
	until(t, tt, "the question", func() bool { mu.Lock(); defer mu.Unlock(); return asked == 1 })
	tt.Advance(time.Second)
	if kind() != settings.BackdropWaves {
		t.Fatalf("nothing chosen: %q", kind())
	}
	answer(true, nil)
	click(t, tt, "Gambar sendiri")
	until(t, tt, "the picture", func() bool { return kind() == settings.BackdropPicture })
	was, err := os.ReadFile(a.backdropFile())
	if err != nil || len(was) == 0 {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	// One that fails says so and leaves the one before.
	answer(false, errors.New("unreadable"))
	click(t, tt, "Ganti gambar")
	until(t, tt, "the reason", func() bool { return tt.HasText("Gambar ini tidak dapat dipakai") })
	if now, _ := os.ReadFile(a.backdropFile()); string(now) != string(was) || kind() != settings.BackdropPicture {
		t.Error("the picture before is gone")
	}
	if left, _ := filepath.Glob(filepath.Join(root, "backdrop.jpg.*")); len(left) != 0 {
		t.Errorf("left over: %q", left)
	}

	b, _ := start(t, root, &fakeEngine{}, &fakePhone{})
	if b.prefs.Peek().Backdrop.Kind != settings.BackdropPicture {
		t.Error("gone after a restart")
	}
}

// What moves behind the pages rests while the phone saves its battery, which is
// asked again as the user comes back.
func TestBackgroundRestsToSavePower(t *testing.T) {
	p := &fakePhone{savesPower: true}
	a, tt := start(t, t.TempDir(), &fakeEngine{}, p)
	until(t, tt, "the phone's word", func() bool { return a.savesPower.Peek() })
	p.mu.Lock()
	p.savesPower = false
	p.mu.Unlock()
	a.returned()
	until(t, tt, "another word", func() bool { return !a.savesPower.Peek() })
}

// Glass is a switch of the settings that is kept, and has the pages keep their
// place.
func TestChooseGlass(t *testing.T) {
	root := t.TempDir()
	a, tt := start(t, root, &fakeEngine{}, &fakePhone{})
	shows(tt, pageSettings, a)
	name := i18n.T(lang(), "settings.glass")
	on := func(tt *ui.Tester) bool {
		b, ok := tt.AccessByRole(ui.RoleSwitch, name)
		return ok && b.Checked
	}
	if on(tt) {
		t.Fatal("glass at first")
	}
	click(t, tt, name)
	until(t, tt, "glass", func() bool { return a.prefs.Peek().Glass && on(tt) })
	if b := a.prefs.Peek().Backdrop; b.Kind != settings.BackdropGlow || !b.Moves || a.page.Peek() != pageSettings {
		t.Errorf("behind it %+v, on page %d", b, a.page.Peek())
	}
	b, again := start(t, root, &fakeEngine{}, &fakePhone{})
	shows(again, pageSettings, b)
	if !b.prefs.Peek().Glass || !on(again) {
		t.Error("gone after a restart")
	}
}

// In glass the navigation floats over the page, whose last item stays clear of it.
func TestGlazeKeepsTheEndOfAPageClear(t *testing.T) {
	a, tt := start(t, t.TempDir(), &fakeEngine{}, &fakePhone{})
	a.set(func(s *settings.Settings) { kui.SetGlass(s, true) })
	shows(tt, pageSettings, a)
	for range 40 {
		tt.Scroll(ui.Point{X: 200, Y: 300}, 0, 400)
		tt.Advance(100 * time.Millisecond)
	}
	last, ok := tt.Find("Lisensi")
	bar, there := tt.Find("Navigasi utama")
	if !ok || !there || last.Y+last.H > bar.Y {
		t.Errorf("the last item %+v (%v), the navigation %+v (%v)", last, ok, bar, there)
	}
}

// A switch that is on can be told from one that is off where the color of one's
// own is white, too. Keepin changes MyGo for it.
func TestSwitchOnWhite(t *testing.T) {
	if os.Getenv("KEEPIN_PATCHED_MYGO") == "" {
		t.Skip("run go run ./cmd/keepin-mobile/patched go test ./cmd/keepin-mobile")
	}
	a, tt := start(t, t.TempDir(), &fakeEngine{}, &fakePhone{})
	tt.SetDark(true)
	a.set(func(s *settings.Settings) { s.Tint, s.Glass = "own:200:0", true })
	shows(tt, pageSettings, a)
	sw, ok := tt.AccessByRole(ui.RoleSwitch, i18n.T(lang(), "settings.glass"))
	if !ok || !sw.Checked {
		t.Fatalf("no switch: %+v", sw)
	}
	tt.Advance(time.Second)
	img, b := tt.Image(), sw.Bounds
	y := int(b.Y + b.H/2)
	knob, track := img.RGBAAt(int(b.X+b.W-16), y), img.RGBAAt(int(b.X+10), y)
	if track.R < 250 || knob.R > 90 {
		t.Errorf("the knob is %v on %v", knob, track)
	}
}

// TestLookShots draws what the choosers do into KEEPIN_SHOTS, to look at.
func TestLookShots(t *testing.T) {
	out := os.Getenv("KEEPIN_SHOTS")
	if out == "" {
		t.Skip("set KEEPIN_SHOTS to a folder")
	}
	kui.RegisterFonts()
	for _, v := range []struct {
		name, tint, kind string
		scale            float32
		open             func(*app)
		page             int
		dark, glass      bool
	}{{"tint", "matcha", "", 1, (*app).askTint, pageSettings, false, false}, {"tint-own-dark", "own:210:80", settings.BackdropGlow, 1, (*app).askTint, pageSettings, true, false},
		{"tint-large", "rose", "", 1.5, (*app).askTint, pageSettings, false, false}, {"backdrop", "indigo", settings.BackdropPicture, 1, (*app).askBackdrop, pageSettings, false, false},
		{"waves", "sea", settings.BackdropWaves, 1, nil, pageDownload, false, false}, {"picture-dark", "chili", settings.BackdropPicture, 1, nil, pageDownload, true, false},
		{"glow-history", "candy", settings.BackdropGlow, 1, nil, pageHistory, false, false}, {"picture-settings", "reef", settings.BackdropPicture, 1, nil, pageSettings, false, false},
		{"glass-dark", "indigo", "", 1, nil, pageSettings, true, true}, {"glass-light", "sea", "", 1, nil, pageSettings, false, true},
		{"glass-picture", "keepin", settings.BackdropPicture, 1, nil, pageSettings, true, true}, {"glass-waves", "mint", settings.BackdropWaves, 1, (*app).askBackdrop, pageSettings, true, true},
		{"glass-download", "candy", "", 1, nil, pageDownload, true, true}, {"waves-dark", "sea", settings.BackdropWaves, 1, nil, pageDownload, true, false},
		{"tint-white", "own:210:0", "", 1, (*app).askTint, pageSettings, true, false},
		{"picture-sheet", "sea", settings.BackdropPicture, 1, (*app).askBackdrop, pageSettings, true, true}} {
		root := t.TempDir()
		a := newApp(root, &fakeEngine{}, &fakePhone{})
		if err := os.WriteFile(a.backdropFile(), photo(900, 1600, 220), 0o600); err != nil {
			t.Fatal(err)
		}
		tt := ui.NewTesterWith(a.view, 393, 851, ui.TesterOptions{Dark: v.dark})
		tt.SetScale(2)
		if v.scale != 1 {
			tt.SetPreferences(ui.Preferences{TextScale: v.scale})
		}
		a.set(func(s *settings.Settings) {
			s.Tint = v.tint
			if v.kind != "" {
				s.Backdrop = settings.Backdrop{Kind: v.kind, Clear: 60, Moves: v.glass}
			}
			kui.SetGlass(s, v.glass)
		})
		shows(tt, v.page, a)
		if v.open != nil {
			ui.Untrack(func() int { v.open(a); return 0 })
			tt.Advance(time.Second)
		}
		if v.name == "picture-sheet" { // its sliders, the picture above them
			for range 12 {
				tt.Scroll(ui.Point{X: 20, Y: 600}, 0, 60)
				tt.Advance(50 * time.Millisecond)
			}
		}
		for range 100 { // the drawing is made off the window's thread
			tt.Frame()
			time.Sleep(10 * time.Millisecond)
		}
		f, err := os.Create(filepath.Join(out, "m-"+v.name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
		f.Close()
		tt.Close()
	}
}
