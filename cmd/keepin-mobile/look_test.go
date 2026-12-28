package main

import (
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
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
	chosen, fail, asked := false, error(nil), 0
	p := &fakePhone{picture: func(to string) (bool, error) {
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
	until(t, tt, "the question", func() bool { return asked == 1 })
	tt.Advance(time.Second)
	if kind() != settings.BackdropWaves {
		t.Fatalf("nothing chosen: %q", kind())
	}
	chosen = true
	click(t, tt, "Gambar sendiri")
	until(t, tt, "the picture", func() bool { return kind() == settings.BackdropPicture })
	was, err := os.ReadFile(a.backdropFile())
	if err != nil || len(was) == 0 {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	// One that fails says so and leaves the one before.
	chosen, fail = false, errors.New("unreadable")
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
		dark             bool
	}{{"tint", "matcha", "", 1, (*app).askTint, pageSettings, false}, {"tint-own-dark", "own:210:80", settings.BackdropGlow, 1, (*app).askTint, pageSettings, true},
		{"tint-large", "rose", "", 1.5, (*app).askTint, pageSettings, false}, {"backdrop", "indigo", settings.BackdropPicture, 1, (*app).askBackdrop, pageSettings, false},
		{"waves", "sea", settings.BackdropWaves, 1, nil, pageDownload, false}, {"picture-dark", "chili", settings.BackdropPicture, 1, nil, pageDownload, true},
		{"glow-history", "candy", settings.BackdropGlow, 1, nil, pageHistory, false}, {"picture-settings", "reef", settings.BackdropPicture, 1, nil, pageSettings, false}} {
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
				s.Backdrop = settings.Backdrop{Kind: v.kind, Clear: 60}
			}
		})
		shows(tt, v.page, a)
		if v.open != nil {
			ui.Untrack(func() int { v.open(a); return 0 })
			tt.Advance(time.Second)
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
