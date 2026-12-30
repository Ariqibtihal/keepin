package main

import (
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"keepin.my.id/desktop/cmd/keepin-mobile/phone"
	"keepin.my.id/desktop/internal/settings"
	kui "keepin.my.id/desktop/internal/ui"
)

const swipedTitle = "Resep nasi goreng kampung 3 yang gampang dan enak"

// aside moves the row of title by x, as a finger across does.
func aside(t *testing.T, tt *ui.Tester, title string, x float32) {
	t.Helper()
	r, ok := tt.Find(title)
	if !ok {
		t.Fatalf("no %q; shown: %q", title, tt.Texts())
	}
	swipe(tt, ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}, ui.Point{X: x / 8, Y: 1}, ui.Point{X: x / 3, Y: 2}, ui.Point{X: x * 2 / 3, Y: 2}, ui.Point{X: x, Y: 3})
}

// near tells whether two places are the same to the eye: a spring comes to rest
// slowly.
func near(a, b float32) bool { return a-b < 0.5 && b-a < 0.5 }

func fileOf(a *app, title string) string {
	for _, r := range a.listed.Peek() {
		if r.Title == title {
			return a.path(r)
		}
	}
	return ""
}

// A row moved left offers to delete its file, which asks first; moved right, to
// share it and to take it off the history.
func TestSwipeADownload(t *testing.T) {
	a, tt := scrollApp(t)
	openAt(a, tt, pageHistory)
	file := fileOf(a, swipedTitle)
	if tt.HasText("Bagikan") || tt.HasText("Hapus file") {
		t.Fatal("actions behind a row at rest")
	}
	before, _ := tt.Find(swipedTitle)
	aside(t, tt, swipedTitle, -90)
	if now, _ := tt.Find(swipedTitle); !near(before.X-now.X, swipeWidth) || tt.HasText("Bagikan") || a.sheet.open.Peek() {
		t.Fatalf("moved from %v to %v; shown: %q", before, now, tt.Texts())
	}
	click(t, tt, "Hapus file")
	settled(t, tt, "Ya, hapus")
	if _, err := os.Stat(file); err != nil {
		t.Fatal("deleted before the user confirmed")
	}
	click(t, tt, "Ya, hapus")
	until(t, tt, "the file gone", func() bool { _, err := os.Stat(file); return err != nil })
	if tt.Advance(5 * time.Second); tt.HasText(swipedTitle) || a.swiped.row != nil {
		t.Error("the row stays after its file")
	}

	const next = "Resep nasi goreng kampung 1 yang gampang dan enak"
	kept := fileOf(a, next)
	aside(t, tt, next, 170)
	if !tt.HasText("Bagikan") || tt.HasText("Hapus file") {
		t.Fatalf("shown: %q", tt.Texts())
	}
	n := len(a.listed.Peek())
	click(t, tt, "Hapus dari riwayat")
	until(t, tt, "the entry gone", func() bool { return len(a.listed.Peek()) == n-1 })
	if _, err := os.Stat(kept); err != nil {
		t.Error("removing the entry took the file")
	}
	// A file deleted outside of Keepin has neither to delete nor to share.
	const lost = "Resep nasi goreng kampung 2 yang gampang dan enak"
	if err := os.Remove(fileOf(a, lost)); err != nil {
		t.Fatal(err)
	}
	a.refresh()
	until(t, tt, "a row without a file", func() bool { return tt.HasText("File sudah dihapus") })
	tt.Advance(5 * time.Second)
	before, _ = tt.Find(lost)
	aside(t, tt, lost, -90)
	if now, _ := tt.Find(lost); !near(now.X, before.X) || tt.HasText("Hapus file") {
		t.Error("a file that is gone can be deleted")
	}
	aside(t, tt, lost, 90)
	if tt.HasText("Bagikan") || !tt.HasText("Hapus dari riwayat") {
		t.Errorf("shown: %q", tt.Texts())
	}
}

// One row is aside at a time. A tap on it puts it back and plays nothing, and
// so does leaving the page; a small move opens nothing.
func TestSwipedRowGoesBack(t *testing.T) {
	a, tt := scrollApp(t)
	openAt(a, tt, pageHistory)
	const other = "Resep nasi goreng kampung 1 yang gampang dan enak"
	rest, _ := tt.Find(swipedTitle)
	at := func(title string) float32 { r, _ := tt.Find(title); return r.X }
	aside(t, tt, swipedTitle, -90)
	aside(t, tt, other, 170)
	if !near(at(swipedTitle), rest.X) || !near(at(other), rest.X+2*swipeWidth) {
		t.Errorf("rows at %v and %v", at(swipedTitle), at(other))
	}
	r, _ := tt.Find(other)
	swipe(tt, ui.Point{X: r.X + 20, Y: r.Y + r.H/2})
	if !near(at(other), rest.X) || a.sheet.open.Peek() || a.player.now.Peek() != nil {
		t.Error("a tap on a row aside does more than put it back")
	}
	aside(t, tt, other, -90)
	a.page.Set(pageSettings)
	tt.Advance(time.Second)
	openAt(a, tt, pageHistory)
	if !near(at(other), rest.X) {
		t.Error("the row is still aside on the way back")
	}
	r, _ = tt.Find(other)
	tt.FingerDown(ui.Point{X: 196, Y: r.Y})
	tt.FingerMove(ui.Point{X: 180, Y: r.Y})
	tt.Advance(100 * time.Millisecond)
	tt.FingerMove(ui.Point{X: 176, Y: r.Y})
	tt.Advance(200 * time.Millisecond)
	tt.FingerUp(ui.Point{X: 176, Y: r.Y})
	tt.Advance(time.Second)
	if !near(at(other), rest.X) || a.sheet.open.Peek() || a.player.now.Peek() != nil {
		t.Error("a small move sideways opens something")
	}
}

// A thumb that sets off far sideways on a row and then goes along the list
// scrolls it, and leaves the row where it was.
func TestThumbOverARowScrolls(t *testing.T) {
	a, tt := scrollApp(t)
	openAt(a, tt, pageHistory)
	before, _ := tt.Find(swipedTitle)
	swipe(tt, ui.Point{X: 196, Y: before.Y + 10}, ui.Point{X: -20, Y: -4}, ui.Point{X: -44, Y: -16}, ui.Point{X: -50, Y: -80}, ui.Point{X: -52, Y: -180})
	after, ok := tt.Find(swipedTitle)
	if ok && (before.Y-after.Y < 100 || !near(after.X, before.X)) {
		t.Errorf("the row went from %v to %v", before, after)
	}
	if a.swiped.row != nil {
		t.Error("the row counts as aside")
	}
	for _, n := range tt.AccessAll() {
		if n.Name == "" && n.Value == "" && n.Role == 0 && n.Bounds.Y > 0 && n.Bounds.H < 800 {
			t.Errorf("a screen reader stops at nothing: %+v", n)
		}
	}
}

// The latest downloads on the first page move aside, too.
func TestSwipeOnTheFirstPage(t *testing.T) {
	root := t.TempDir()
	files(t, root, "Satu.mp4")
	a, tt := start(t, root, &fakeEngine{}, &fakePhone{draw: func(string, string) (phone.Picture, error) { return phone.Picture{Millis: 5000}, nil }})
	settled(t, tt, "Terakhir diunduh")
	aside(t, tt, "Satu", -90)
	click(t, tt, "Hapus file")
	settled(t, tt, "Ya, hapus")
	if a.swiped.row != nil {
		t.Error("the row stays aside")
	}
}

// A row that moves aside covers nothing: the background stays to be seen behind
// it, from the first move to the last, and its buttons are as wide as the room
// that it uncovers.
func TestRowAsideStaysClear(t *testing.T) {
	a, tt := scrollApp(t)
	openAt(a, tt, pageHistory)
	r, _ := tt.Find(swipedTitle)
	// Along the row, above its words.
	line := func() (list []color.Color) {
		img := tt.Image()
		for x := range img.Bounds().Dx() {
			list = append(list, img.At(x, int(r.Y)-4))
		}
		return list
	}
	plain := line()
	a.set(func(st *settings.Settings) {
		st.Tint, st.Backdrop = "forest", settings.Backdrop{Kind: settings.BackdropWaves, Clear: 100}
	})
	var bare []color.Color
	until(t, tt, "the background", func() bool {
		was := bare
		bare = line()
		return !slices.Equal(bare, plain) && slices.Equal(bare, was)
	})
	at := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
	tt.FingerDown(at)
	for _, x := range []float32{20, 50, 80, 120, 150} {
		tt.FingerMove(ui.Point{X: at.X + x, Y: at.Y + 1})
		tt.Advance(200 * time.Millisecond)
		now, _ := tt.Find(swipedTitle)
		aside := now.X - r.X
		b, ok := tt.AccessByRole(ui.RoleButton, "Bagikan")
		if !ok || !near(b.Bounds.W, aside/2-swipeGap) {
			t.Errorf("aside by %v, sharing is %v wide", aside, b.Bounds.W)
		}
		from := int(gutter+aside) + 1
		if got := line(); !slices.Equal(got[from:], bare[from:]) {
			t.Errorf("aside by %v, the row hides the background", aside)
		}
	}
	tt.FingerUp(ui.Point{X: at.X + 150, Y: at.Y + 1})
}

// TestSwipeShots draws a row aside, for people to look at.
func TestSwipeShots(t *testing.T) {
	out := os.Getenv("KEEPIN_SHOTS")
	if out == "" {
		t.Skip("set KEEPIN_SHOTS to a folder")
	}
	kui.RegisterFonts()
	for _, dark := range []bool{false, true} {
		for name, x := range map[string]float32{"kiri": -90, "kanan": 170} {
			a, tt := scrollApp(t)
			tt.SetDark(dark)
			a.set(func(st *settings.Settings) {
				st.Tint, st.Backdrop = "forest", settings.Backdrop{Kind: settings.BackdropWaves, Clear: 100}
			})
			openAt(a, tt, pageHistory)
			settled(t, tt, swipedTitle)
			time.Sleep(300 * time.Millisecond)
			tt.Frame()
			aside(t, tt, swipedTitle, x)
			look := "terang"
			if dark {
				look = "gelap"
			}
			f, err := os.Create(filepath.Join(out, "geser-"+name+"-"+look+".png"))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, tt.Image()); err != nil {
				t.Fatal(err)
			}
			f.Close()
		}
	}
}

// A row stays with a finger that sets off near its end, which the row leaves on
// its way, and stays aside as well as one flicked. Keepin changes MyGo for it.
func TestSlowSwipeStays(t *testing.T) {
	if os.Getenv("KEEPIN_PATCHED_MYGO") == "" {
		t.Skip("run go run ./cmd/keepin-mobile/patched go test ./cmd/keepin-mobile")
	}
	a, tt := scrollApp(t)
	openAt(a, tt, pageHistory)
	r, _ := tt.Find(swipedTitle)
	at := ui.Point{X: r.X + r.W - 10, Y: r.Y + 10}
	tt.FingerDown(at)
	for i := range 60 {
		tt.FingerMove(ui.Point{X: at.X - float32(i+1)*2.2, Y: at.Y + float32(i)*0.03})
		tt.Advance(15 * time.Millisecond)
	}
	tt.FingerUp(ui.Point{X: at.X - 133, Y: at.Y + 2})
	tt.Advance(time.Second)
	if now, _ := tt.Find(swipedTitle); !near(r.X-now.X, swipeWidth) || a.sheet.open.Peek() {
		t.Errorf("moved from %v to %v", r, now)
	}
}
