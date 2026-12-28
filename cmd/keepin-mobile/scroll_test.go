package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
	_ "unsafe" // for go:linkname

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"keepin.my.id/desktop/internal/history"
	kui "keepin.my.id/desktop/internal/ui"
)

// scrollApp shows the app on a phone of 1080 by 2400 pixels, with a hundred
// downloads in its history.
func scrollApp(tb testing.TB) (*app, *ui.Tester) {
	tb.Helper()
	if err := kui.RegisterFonts(); err != nil {
		tb.Fatal(err)
	}
	root, err := os.MkdirTemp("", "keepin-scroll")
	if err != nil {
		tb.Fatal(err)
	}
	dir, _ := storage(root)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		tb.Fatal(err)
	}
	hist := history.New(filepath.Join(root, "history.json"), nil)
	hist.Load()
	for i := range 100 {
		e := history.Entry{Key: fmt.Sprintf("a%d", i), Title: fmt.Sprintf("Resep nasi goreng kampung %d yang gampang dan enak", i), Platform: "youtube",
			Format: "MP4 · 1080p", Ext: ".mp4", Size: 1000, Path: filepath.Join(dir, fmt.Sprintf("f%d.mp4", i)), At: time.Now().Add(-time.Duration(i) * time.Hour), Author: "Dapur Kita", Seconds: 75}
		if err := os.WriteFile(e.Path, bytes.Repeat([]byte("x"), 1000), 0o600); err != nil {
			tb.Fatal(err)
		}
		if err := hist.Add(e); err != nil {
			tb.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(root, "history-imported"), nil, 0o600)
	a := newApp(root, &fakeEngine{}, &fakePhone{})
	tt := ui.NewTester(a.view, 393, 873)
	tt.SetScale(2.75)
	tt.SetInsets(28, 0, 16, 0)
	tb.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		a.close(ctx)
		tt.Close()
		a.pictures.reads.Wait()
		os.RemoveAll(root)
	})
	return a, tt
}

// openAt shows a page and waits for what it reads in the background.
func openAt(a *app, tt *ui.Tester, page int) {
	a.page.Set(page)
	for range 10 {
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
}

var middle = ui.Point{X: 196, Y: 500}

// Scrolling only moves the settings: nothing is laid out by size, no text is
// shaped and no binding runs again.
func TestScrollingSettingsOnlyPaints(t *testing.T) {
	a, tt := scrollApp(t)
	openAt(a, tt, pageSettings)
	before := tt.Stats()
	for range 60 {
		tt.Scroll(middle, 0, 23.7)
	}
	s := tt.Stats()
	if made, measured, shaped, ran := s.Made-before.Made, s.Measured-before.Measured, s.Shaped-before.Shaped, s.Bindings-before.Bindings; made+measured+shaped+ran != 0 {
		t.Errorf("60 frames made %d elements, measured %d, shaped %d texts and ran %d bindings", made, measured, shaped, ran)
	}
}

// The pages have no background of their own: the window's shows, in the
// theme's color, up to its edges.
func TestWindowFillsThePages(t *testing.T) {
	a, tt := scrollApp(t)
	for _, dark := range []bool{false, true} {
		tt.SetDark(dark)
		openAt(a, tt, pageSettings)
		tt.Advance(time.Second)
		want := a.ctx.Theme().Background
		img := tt.Image()
		b := img.Bounds()
		for _, p := range [][2]int{{2, 2}, {b.Dx() / 2, 90}, {4, b.Dy() / 2}, {b.Dx() - 3, b.Dy() - 3}} {
			if c := img.RGBAAt(p[0], p[1]); c.R != want.R || c.G != want.G || c.B != want.B || c.A != 255 {
				t.Errorf("dark %v: %v at %v, want %v", dark, c, p, want)
			}
		}
	}
}

func benchScroll(b *testing.B, page int) {
	a, tt := scrollApp(b)
	openAt(a, tt, page)
	b.ReportAllocs()
	before := tt.Stats()
	dy, n := float32(23.7), 0
	for b.Loop() {
		tt.Scroll(middle, 0, dy)
		if n++; n%30 == 0 {
			dy = -dy
		}
	}
	s := tt.Stats()
	b.ReportMetric(float64(s.Painted-before.Painted)/float64(b.N), "painted/op")
	b.ReportMetric(float64(s.Shaped-before.Shaped)/float64(b.N), "shaped/op")
}

func BenchmarkScrollSettings(b *testing.B) { benchScroll(b, pageSettings) }
func BenchmarkScrollHistory(b *testing.B)  { benchScroll(b, pageHistory) }

// swipe moves a finger down at at along path, from there, and lifts it; the
// page goes on for a second.
func swipe(tt *ui.Tester, at ui.Point, path ...ui.Point) {
	tt.FingerDown(at)
	to := at
	for _, m := range path {
		to = ui.Point{X: at.X + m.X, Y: at.Y + m.Y}
		tt.FingerMove(to)
		tt.Advance(8 * time.Millisecond)
	}
	tt.FingerUp(to)
	tt.Advance(time.Second)
}

// A thumb goes up in an arc and often sets off a little sideways: the page
// follows it all the same, wherever it scrolls, and flings on.
func TestScrollFollowsAThumb(t *testing.T) {
	paths := map[string][]ui.Point{
		"straight":        {{X: 0, Y: -9}, {X: 0, Y: -40}, {X: 0, Y: -100}, {X: 0, Y: -180}},
		"slanted":         {{X: 10, Y: -8}, {X: 16, Y: -40}, {X: 20, Y: -100}, {X: 24, Y: -180}},
		"arc to the left": {{X: -7, Y: -5}, {X: -14, Y: -20}, {X: -30, Y: -90}, {X: -44, Y: -180}},
		"sideways first":  {{X: 22, Y: -4}, {X: 30, Y: -12}, {X: 34, Y: -90}, {X: 38, Y: -180}},
	}
	for _, place := range []struct {
		name string
		at   ui.Point
		open func(*app, *ui.Tester) string // and what to watch move
	}{
		{"settings", middle, func(a *app, tt *ui.Tester) string { openAt(a, tt, pageSettings); return "Unduhan bersamaan" }},
		{"history", middle, func(a *app, tt *ui.Tester) string {
			openAt(a, tt, pageHistory)
			return "Resep nasi goreng kampung 6 yang gampang dan enak"
		}},
		{"sheet", ui.Point{X: 196, Y: 700}, func(a *app, tt *ui.Tester) string {
			a.sheet.show("Panjang", func() {
				for i := range 30 {
					ui.Text(fmt.Sprintf("Baris %d", i)).Style(font(sizeBody), s.Padding(12, 0))
				}
			})
			tt.Advance(2 * time.Second)
			return "Baris 12"
		}},
		// A button that takes no press now is part of the page all the same.
		{"disabled button", ui.Point{}, func(a *app, tt *ui.Tester) string {
			a.listed.Set(nil)
			openAt(a, tt, pageSettings)
			r, _ := tt.Find("Hapus semua riwayat")
			tt.Scroll(middle, 0, r.Y-500)
			tt.Advance(time.Second)
			return "Hapus semua riwayat"
		}},
	} {
		for name, path := range paths {
			t.Run(place.name+"/"+name, func(t *testing.T) {
				a, tt := scrollApp(t)
				watched := place.open(a, tt)
				before, ok := tt.Find(watched)
				if !ok {
					t.Fatalf("no %q; shown: %q", watched, tt.Texts())
				}
				at := place.at
				if at == (ui.Point{}) { // on what is watched itself
					at = ui.Point{X: 150, Y: before.Y + before.H/2}
				}
				swipe(tt, at, path...)
				after, ok := tt.Find(watched)
				if moved := before.Y - after.Y; ok && moved < 150 { // gone from a list: it went far
					t.Errorf("a finger that went up by 180 moved the page by %v", moved)
				}
			})
		}
	}
}

// What makes the page follow a thumb takes nothing else from it: a tap still
// presses what it touches, a swipe across presses nothing, and a screen reader
// finds nothing new.
func TestFollowingAThumbTakesNoTap(t *testing.T) {
	a, tt := scrollApp(t)
	openAt(a, tt, pageSettings)
	toggle, ok := tt.Find("Simpan otomatis ke galeri atau Musik")
	if !ok {
		t.Fatalf("shown: %q", tt.Texts())
	}
	place, _ := tt.Find("Lokasi simpan")
	at := ui.Point{X: place.X + 20, Y: place.Y + place.H/2}
	swipe(tt, at, ui.Point{X: 12, Y: 1}, ui.Point{X: 60, Y: 2}, ui.Point{X: 150, Y: 3})
	if a.sheet.open.Peek() {
		t.Error("a swipe across pressed the line under it")
	}
	if now, _ := tt.Find("Simpan otomatis ke galeri atau Musik"); now != toggle {
		t.Errorf("a swipe across moved the page from %v to %v", toggle, now)
	}
	swipe(tt, at)
	if !a.sheet.open.Peek() {
		t.Error("a tap did not press the line under it")
	}
	for _, n := range tt.AccessAll() {
		if n.Name == "" && n.Value == "" && n.Role == 0 && n.Bounds.Y > 0 { // what is behind the sheet covers the screen
			t.Errorf("a screen reader stops at nothing: %+v", n)
		}
	}
}

// A finger across a field still chooses its text, also one that drifts (the
// slider of a video is in TestPlayerFromTheHistory).
func TestFieldKeepsAFingerAcross(t *testing.T) {
	a, tt := scrollApp(t)
	for page, name := range map[int]string{pageDownload: "Tautan video", pageHistory: "Cari di riwayat"} {
		openAt(a, tt, page)
		if err := tt.Focus(name); err != nil {
			t.Fatal(err)
		}
		tt.Type("https://contoh.test/video")
		tt.Frame()
		r, _ := tt.Find(name)
		paths := [][]ui.Point{{{X: 12, Y: 1}, {X: 50, Y: 2}, {X: 100, Y: 3}}}
		if page == pageHistory { // the link's is Android's own on a phone
			paths = append(paths, []ui.Point{{X: 4, Y: -8}, {X: 20, Y: -10}, {X: 50, Y: -12}, {X: 100, Y: -14}})
		}
		for _, path := range paths {
			swipe(tt, ui.Point{X: r.X + 10, Y: r.Y + r.H/2}, path...)
			if chosen := tt.TextInputState(); chosen.Start == chosen.End {
				t.Errorf("%s: a finger along %v chose nothing", name, path)
			}
		}
	}
}

// A swipe across the list does not bring up the menu of the search field.
func TestSwipeAcrossTheListLeavesTheFieldAlone(t *testing.T) {
	a, tt := scrollApp(t)
	openAt(a, tt, pageHistory)
	if err := tt.Focus("Cari di riwayat"); err != nil {
		t.Fatal(err)
	}
	tt.Type("nasi")
	openAt(a, tt, pageHistory)
	swipe(tt, middle, ui.Point{X: 12, Y: 1}, ui.Point{X: 60, Y: 2}, ui.Point{X: 150, Y: 3})
	if menu, _ := tt.EditMenu(); len(menu) > 0 {
		t.Errorf("a swipe across the list shows %q", menu)
	}
	if err := tt.Focus("Cari di riwayat"); err != nil || !tt.Focused("Cari di riwayat") {
		t.Errorf("the field does not take the focus again: %v", err)
	}
}

// A sheet follows a thumb on its grabber as on its lines.
func TestSheetClosesByItsGrabber(t *testing.T) {
	for name, path := range map[string][]ui.Point{
		"straight":       {{X: 0, Y: 9}, {X: 0, Y: 40}, {X: 0, Y: 120}, {X: 0, Y: 260}},
		"slanted":        {{X: 10, Y: 8}, {X: 16, Y: 40}, {X: 20, Y: 120}, {X: 24, Y: 260}},
		"sideways first": {{X: 22, Y: 4}, {X: 30, Y: 14}, {X: 34, Y: 120}, {X: 38, Y: 260}},
	} {
		t.Run(name, func(t *testing.T) {
			a, tt := scrollApp(t)
			openAt(a, tt, pageSettings)
			a.sheet.show("Panjang", func() {
				for i := range 6 {
					ui.Text(fmt.Sprintf("Baris %d", i)).Style(font(sizeBody), s.Padding(12, 0))
				}
			})
			tt.Advance(2 * time.Second)
			first, ok := tt.Find("Baris 0")
			if !ok {
				t.Fatalf("shown: %q", tt.Texts())
			}
			swipe(tt, ui.Point{X: 196, Y: first.Y - 11}, path...)
			if a.sheet.open.Peek() {
				t.Error("the sheet stayed")
			}
		})
	}
}

// overscrollKind is how MyGo shows a page pushed past its end. The tests run
// on Windows, which has nothing of the kind; 2 is Android's stretch.
//
//go:linkname overscrollKind github.com/egoist/mygo/ui.overscrollKind
var overscrollKind uint8

// A page flung against its end springs back for half a second. A finger that
// lands in that time and goes the other way moves the page all the same: it
// once undid the stretch alone, and quick swipes left the page stuck. Keepin
// changes MyGo for it, so this runs by ./cmd/keepin-mobile/patched.
func TestScrollLeavesAnEndAtOnce(t *testing.T) {
	if os.Getenv("KEEPIN_PATCHED_MYGO") == "" {
		t.Skip("run go run ./cmd/keepin-mobile/patched go test ./cmd/keepin-mobile")
	}
	was := overscrollKind
	overscrollKind = 2
	defer func() { overscrollKind = was }()
	flick := func(tt *ui.Tester, x, y, dy float32) {
		tt.FingerDown(ui.Point{X: x, Y: y - dy/2})
		for i := 1; i <= 11; i++ {
			tt.FingerMove(ui.Point{X: x, Y: y - dy/2 + dy*float32(i)/11})
			tt.Advance(8 * time.Millisecond)
		}
		tt.FingerUp(ui.Point{X: x, Y: y + dy/2})
	}
	for _, place := range []struct {
		name        string
		y           float32
		open        func(*app, *ui.Tester)
		first, last string // what to watch at the top and at the bottom
	}{
		{"settings", 480, func(a *app, tt *ui.Tester) { openAt(a, tt, pageSettings) }, "Lokasi simpan", "Hapus semua riwayat"},
		{"history", 480, func(a *app, tt *ui.Tester) { openAt(a, tt, pageHistory) },
			"Resep nasi goreng kampung 4 yang gampang dan enak", "Resep nasi goreng kampung 96 yang gampang dan enak"},
		{"sheet", 640, func(a *app, tt *ui.Tester) {
			a.sheet.show("Panjang", func() {
				for i := range 60 {
					ui.Text(fmt.Sprintf("Baris %d", i)).Style(font(sizeBody), s.Padding(12, 0))
				}
			})
			tt.Advance(2 * time.Second)
		}, "", "Baris 55"}, // pulled down at its top, a sheet closes
	} {
		t.Run(place.name, func(t *testing.T) {
			a, tt := scrollApp(t)
			place.open(a, tt)
			for _, end := range []struct {
				name, watched string
				toward        float32 // the finger's way to the end
			}{{"top", place.first, 1}, {"bottom", place.last, -1}} {
				if end.watched == "" {
					continue
				}
				for _, gap := range []time.Duration{50, 100, 200, 300} {
					tt.Scroll(ui.Point{X: 196, Y: place.y}, 0, -end.toward*90000)
					tt.Advance(3 * time.Second)
					before, ok := tt.Find(end.watched)
					if !ok {
						t.Fatalf("no %q at the %s; shown: %q", end.watched, end.name, tt.Texts())
					}
					flick(tt, 196, place.y, end.toward*300)
					tt.Advance(gap * time.Millisecond)
					flick(tt, 196, place.y, -end.toward*150)
					tt.Advance(gap * time.Millisecond)
					after, ok := tt.Find(end.watched)
					if moved := (before.Y - after.Y) * end.toward; ok && moved < 120 {
						t.Errorf("%s, %v after the end: a finger that went back by 150 moved the page by %.0f", end.name, gap*time.Millisecond, moved)
					}
				}
			}
		})
	}
}
