package main

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"keepin.my.id/desktop/internal/i18n"
	"keepin.my.id/desktop/internal/settings"
	kui "keepin.my.id/desktop/internal/ui"
)

// The downloads get their cards in glass only, as solid as the settings say, and
// the choice is offered only there.
func TestCardsBehindDownloads(t *testing.T) {
	a, tt := scrollApp(t)
	name := i18n.T(lang(), "settings.rows")
	set := func(glass bool, rows int) {
		a.set(func(st *settings.Settings) {
			st.Glass = glass
			st.SetRowsShare(rows)
			st.Backdrop = settings.Backdrop{Kind: settings.BackdropWaves, Clear: 100}
		})
		tt.Advance(time.Second)
	}
	height := func() float32 {
		openAt(a, tt, pageHistory)
		first, ok := tt.Find("Resep nasi goreng kampung 0 yang gampang dan enak")
		second, there := tt.Find("Resep nasi goreng kampung 1 yang gampang dan enak")
		if !ok || !there {
			t.Fatal("no downloads")
		}
		return second.Y - first.Y
	}
	set(false, 60)
	plain := height()
	set(true, 0)
	if h := height(); h != plain {
		t.Errorf("without cards a row takes %v, not %v", h, plain)
	}
	set(true, 60)
	if h := height(); h <= plain {
		t.Errorf("the cards touch: %v, without them %v", h, plain)
	}
	for _, glass := range []bool{true, false} {
		set(glass, 60)
		openAt(a, tt, pageSettings)
		if tt.HasText(name) != glass {
			t.Errorf("glass %v, and the choice is offered: %v", glass, !glass)
		}
	}
	set(true, 0)
	ui.Untrack(func() int { a.askRows(); return 0 })
	tt.Advance(time.Second)
	line, ok := tt.AccessByRole(ui.RoleSlider, i18n.T(lang(), "settings.rows.share"))
	if !ok {
		t.Fatal("no slider")
	}
	b := line.Bounds
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	until(t, tt, "the choice to be kept", func() bool { return a.prefs.Peek().RowsShare() == 50 })
}

// TestRowsShots draws them into KEEPIN_SHOTS; KEEPIN_BACKDROP is a picture to lay
// behind them.
func TestRowsShots(t *testing.T) {
	out := os.Getenv("KEEPIN_SHOTS")
	if out == "" {
		t.Skip("set KEEPIN_SHOTS to a folder")
	}
	back := photo(900, 1600, 220)
	if name := os.Getenv("KEEPIN_BACKDROP"); name != "" {
		var err error
		if back, err = os.ReadFile(name); err == nil {
			back, err = kui.KeepBackdrop(back)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, v := range []struct {
		name string
		rows int
		dark bool
		page int
		open bool
	}{{"0", 0, true, pageHistory, false}, {"50", 50, true, pageHistory, false}, {"100", 100, true, pageHistory, false}, {"terang-50", 50, false, pageHistory, false},
		{"unduh-50", 50, true, pageDownload, false}, {"atur", 50, true, pageSettings, true}} {
		a, tt := scrollApp(t)
		tt.SetDark(v.dark)
		if err := os.WriteFile(a.backdropFile(), back, 0o600); err != nil {
			t.Fatal(err)
		}
		a.set(func(st *settings.Settings) {
			st.Backdrop = settings.Backdrop{Kind: settings.BackdropPicture, Clear: 70}
			kui.SetGlass(st, true)
			st.SetRowsShare(v.rows)
		})
		for i := range 12 {
			os.MkdirAll(filepath.Join(a.root, "pictures"), 0o700)
			os.WriteFile(filepath.Join(a.root, "pictures", fmt.Sprintf("a%d.jpg", i)), photo(480, 270, uint8(40+17*i)), 0o600)
		}
		openAt(a, tt, v.page)
		if v.open {
			ui.Untrack(func() int { a.askRows(); return 0 })
			tt.Advance(time.Second)
		}
		for range 150 {
			tt.Frame()
			time.Sleep(10 * time.Millisecond)
		}
		f, err := os.Create(filepath.Join(out, "kartu-"+v.name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
}
