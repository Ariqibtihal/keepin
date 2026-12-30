package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"keepin.my.id/desktop/cmd/keepin-mobile/phone"
	"keepin.my.id/desktop/internal/apperr"
	"keepin.my.id/desktop/internal/clip"
	"keepin.my.id/desktop/internal/engine"
	"keepin.my.id/desktop/internal/history"
	"keepin.my.id/desktop/internal/jobs"
)

// longVideo is video of ten minutes.
func longVideo() *fakeEngine {
	return &fakeEngine{look: func(context.Context) (*engine.Lookup, error) {
		r := video()
		r.Media.Duration = 10 * time.Minute
		return r, nil
	}, run: func(ctx context.Context, _ engine.Job, _ func(engine.Progress)) (*engine.Result, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
}

// write puts text in the field of a time, as a user who selects it all first.
func write(t *testing.T, tt *ui.Tester, field, text string) {
	t.Helper()
	n, ok := tt.AccessByRole(ui.RoleTextField, field)
	if !ok {
		t.Fatalf("no field %q; shown: %q", field, tt.Texts())
	}
	tt.ClickAt(ui.Point{X: n.Bounds.X + n.Bounds.W/2, Y: n.Bounds.Y + n.Bounds.H/2})
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type(text)
	tt.Frame()
}

func value(t *testing.T, tt *ui.Tester, field string) string {
	t.Helper()
	n, ok := tt.AccessByRole(ui.RoleTextField, field)
	if !ok {
		t.Fatalf("no field %q", field)
	}
	return n.Value
}

func TestPartOfAVideo(t *testing.T) {
	a, tt := start(t, t.TempDir(), longVideo(), &fakePhone{})
	a.share("https://youtu.be/aaaaaaaaaaa?t=80")
	until(t, tt, "choices", func() bool { return tt.HasText("Potong bagian") })
	if tt.Checked("Potong bagian") {
		t.Fatal("the link's time turned the part on")
	}
	click(t, tt, "Potong bagian")
	// The shared link shows without its time, which is not lost.
	if a.input.Peek() != watch || value(t, tt, "Mulai") != "1:20" || value(t, tt, "Selesai") != "10:00" {
		t.Fatalf("%q from %s to %s", a.input.Peek(), value(t, tt, "Mulai"), value(t, tt, "Selesai"))
	}
	// The same video from another moment.
	a.share("https://youtu.be/aaaaaaaaaaa?start=100&end=130")
	tt.Frame()
	click(t, tt, "Potong bagian")
	if value(t, tt, "Mulai") != "1:40" || value(t, tt, "Selesai") != "2:10" {
		t.Fatalf("shared again: from %s to %s", value(t, tt, "Mulai"), value(t, tt, "Selesai"))
	}
	write(t, tt, "Selesai", "1.30")
	b, ok := tt.AccessByRole(ui.RoleButton, "Unduh video")
	a.download() // whatever pressed it
	if !ok || !b.Disabled || len(a.queue.Snapshot()) != 0 || !tt.HasText("minimal 1 detik") {
		t.Fatalf("queued a part that ends before it starts: %q", tt.Texts())
	}
	write(t, tt, "Selesai", "2.05") // a number pad has no colon
	typing := func() bool { n, ok := tt.AccessByRole(ui.RoleTextField, "Selesai"); return ok && n.Focused }
	if !typing() {
		t.Fatal("no field to type in")
	}
	if tt.Key(0, ui.KeyEnter); typing() {
		t.Error("the number pad stays over what comes next")
	}
	if !tt.HasText("Panjang 0:25 · ≈") {
		t.Errorf("no length and size: %q", tt.Texts())
	}
	// Every format tells the size of the part, not of the whole video.
	for _, opt := range a.lookup.Peek().Options {
		if whole := optionSize(opt); whole != "" && (tt.HasExactText(whole) || strings.Contains(strings.Join(tt.Texts(), "\n"), " · "+whole)) {
			t.Errorf("a format still tells %s, the whole video's", whole)
		}
	}
	if part := optionSize(a.part.Of(a.lookup.Peek().Options[a.selected.Peek()])); !strings.HasPrefix(part, "≈") || !tt.HasExactText(part) {
		t.Errorf("no format of %s: %q", part, tt.Texts())
	}
	shoot1(t, tt, "part-hp")
	click(t, tt, "Unduh video")
	want := clip.Range{From: 100 * time.Second, To: 125 * time.Second}
	js := a.queue.Snapshot()
	if len(js) != 1 || js[0].Part != want {
		t.Fatalf("queued %+v, want %v", js, want)
	}
}

func TestPartByFinger(t *testing.T) {
	a, tt := start(t, t.TempDir(), longVideo(), &fakePhone{})
	a.share(watch)
	until(t, tt, "choices", func() bool { return tt.HasText("Potong bagian") })
	click(t, tt, "Potong bagian")
	bar, ok := tt.AccessByRole(ui.RoleGroup, "Bagian yang disimpan")
	if !ok || bar.Bounds.H < touch {
		t.Fatalf("slider %v, %v high", ok, bar.Bounds.H)
	}
	r := bar.Bounds
	y := r.Y + r.H/2
	tt.FingerDown(ui.Point{X: r.X + r.W - 10, Y: y})
	for _, x := range []float32{0.9, 0.7, 0.5} {
		tt.FingerMove(ui.Point{X: r.X + 10 + (r.W-20)*x, Y: y})
	}
	tt.FingerUp(ui.Point{X: r.X + 10 + (r.W-20)*0.5, Y: y})
	tt.Frame()
	if got := value(t, tt, "Selesai"); got != "5:00" {
		t.Errorf("a finger drew the end to %s, want 5:00", got)
	}
	if got := value(t, tt, "Mulai"); got != "0:00" {
		t.Errorf("the start went along, to %s", got)
	}
}

func TestPartInQueueAndHistory(t *testing.T) {
	part := clip.Range{From: 80 * time.Second, To: 125 * time.Second}
	j := jobs.Job{ID: 1, Key: "k", Title: "Video uji", Platform: "youtube", HasOption: true, Option: video().Options[0], Part: part,
		Whole: true, State: jobs.Downloading, Duration: 10 * time.Minute, ETA: -1}
	if got := about(j); got != "YouTube · 720p · MP4 · 1:20–\u20602:05 · diunduh utuh, lalu dipotong" {
		t.Errorf("the queue says %q", got)
	}
	a, tt := start(t, t.TempDir(), &fakeEngine{}, &fakePhone{})
	j.State, j.Path, j.Err = jobs.Done, a.dir+"/Video uji (1.20-2.05).mp4", apperr.Code("")
	a.finished(j)
	es := a.history.Entries()
	if len(es) != 1 || es[0].Part != part || es[0].Seconds != 45 {
		t.Fatalf("history holds %+v", es)
	}
	a.refresh()
	a.page.Set(pageHistory)
	until(t, tt, "the part", func() bool { return tt.HasText("1:20–\u20602:05") && tt.HasText("00:45") })
}

// Android counts the pictures before the start of a part, which it needs and does
// not show: 15 seconds were 16 in the player.
func TestPlayerTellsThePartsLength(t *testing.T) {
	a, _ := start(t, t.TempDir(), &fakeEngine{}, &fakePhone{})
	end := phone.PlayerState{Position: 15900 * time.Millisecond, Duration: 15900 * time.Millisecond}
	p := a.newPlayback(row{Entry: history.Entry{Part: clip.Range{From: time.Minute, To: 75 * time.Second}}})
	p.told(end)
	if at, length := p.at.Peek(), p.length.Peek(); at != 15*time.Second || length != 15*time.Second {
		t.Errorf("a part of 15 s ends at %v of %v", at, length)
	}
	whole := a.newPlayback(row{})
	whole.told(end)
	if got := whole.length.Peek(); got != end.Duration {
		t.Errorf("a whole video is %v long, not %v", got, end.Duration)
	}
}

// A finger that rests on the slider and then scrolls the page leaves the part
// as it was.
func TestScrollingFromThePartsSlider(t *testing.T) {
	a, tt := start(t, t.TempDir(), longVideo(), &fakePhone{})
	a.share(watch)
	until(t, tt, "choices", func() bool { return tt.HasText("Potong bagian") })
	click(t, tt, "Potong bagian")
	r, _ := tt.Find("Bagian yang disimpan")
	tt.Resize(360, 640)
	tt.Scroll(ui.Point{X: 180, Y: 320}, 0, r.Y-400)
	tt.Advance(time.Second)
	bar, ok := tt.AccessByRole(ui.RoleGroup, "Bagian yang disimpan")
	if !ok || bar.Bounds.Y < 200 || bar.Bounds.Y > 500 {
		t.Fatalf("slider %v at %v", ok, bar.Bounds)
	}
	r = bar.Bounds
	at := ui.Point{X: r.X + r.W*0.4, Y: r.Y + r.H/2}
	tt.FingerDown(at)
	tt.Advance(300 * time.Millisecond)
	if value(t, tt, "Mulai") == "0:00" {
		t.Fatal("a finger resting on the slider moves nothing")
	}
	for dy := float32(10); dy <= 120; dy += 10 {
		tt.FingerMove(ui.Point{X: at.X, Y: at.Y - dy})
	}
	tt.FingerUp(ui.Point{X: at.X, Y: at.Y - 120})
	tt.Frame()
	now, _ := tt.AccessByRole(ui.RoleGroup, "Bagian yang disimpan")
	if now.Bounds.Y == r.Y {
		t.Fatal("the page did not scroll")
	}
	if from, to := value(t, tt, "Mulai"), value(t, tt, "Selesai"); from != "0:00" || to != "10:00" {
		t.Errorf("scrolling left the part from %s to %s", from, to)
	}
}
