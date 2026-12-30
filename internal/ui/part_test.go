package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"keepin.my.id/desktop/internal/clip"
	"keepin.my.id/desktop/internal/i18n"
	"keepin.my.id/desktop/internal/jobs"
	"keepin.my.id/desktop/internal/planner"
	"keepin.my.id/desktop/internal/platform"
	"keepin.my.id/desktop/internal/settings"
)

// partHarness shows a found video, its part section in the window.
func partHarness(t *testing.T, url string) *harness {
	t.Helper()
	h := newHarness(t, 960, 1400, false, settings.Defaults())
	h.tt.Frame()
	h.search(url)
	h.until("result", func() bool { return h.tt.HasText("1920 × 1080") && h.tt.HasExactText("Potong bagian") })
	return h
}

// retype puts text in the field named, as a user who selects it all first.
func (h *harness) retype(field, text string) {
	h.t.Helper()
	n, ok := h.tt.AccessByRole(ui.RoleTextField, field)
	if !ok {
		h.t.Fatalf("no field %q", field)
	}
	h.tt.ClickAt(ui.Point{X: n.Bounds.X + n.Bounds.W/2, Y: n.Bounds.Y + n.Bounds.H/2})
	h.tt.Key(ui.Cmd, ui.KeyA)
	h.tt.Type(text)
	h.tt.Frame()
}

func (h *harness) click(what string) {
	h.t.Helper()
	if err := h.tt.Click(what); err != nil {
		h.t.Fatal(err)
	}
	h.tt.Frame()
}

// theDownload is the one Download of the video on screen.
func (h *harness) theDownload() ui.AccessInfo {
	h.t.Helper()
	for _, n := range h.tt.AccessAll() {
		if n.Role == ui.RoleButton && strings.HasPrefix(n.Name, "Unduh MP4") {
			return n
		}
	}
	h.t.Fatal("no Download button")
	return ui.AccessInfo{}
}

func (h *harness) download() {
	h.t.Helper()
	b := h.theDownload().Bounds
	h.tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	h.tt.Frame()
}

func (h *harness) downloadOff() bool { h.t.Helper(); return h.theDownload().Disabled }

func TestPartIsOffUntilAsked(t *testing.T) {
	h := partHarness(t, bunnyURL)
	if h.tt.Checked("Potong bagian") || h.tt.HasText("Mulai") {
		t.Fatal("a part is asked for before the user did")
	}
	h.download()
	if js := h.jobs.Snapshot(); len(js) != 1 || js[0].Part.Set() {
		t.Fatalf("queued %+v, want the whole video", js)
	}
}

func TestPartGoesToTheQueue(t *testing.T) {
	h := partHarness(t, bunnyURL)
	h.click("Potong bagian")
	if !h.tt.HasText("Panjang 10:35") {
		t.Fatalf("the whole video is not where it starts: %v", h.tt.Texts())
	}
	h.retype("Mulai", "80")
	h.retype("Selesai", "2.05")
	for _, want := range []string{"Panjang 0:45", "≈", "hanya bagian ini yang diunduh", "Bagian 1:20–2:05"} {
		if !h.tt.HasText(want) {
			t.Errorf("lacks %q: %v", want, h.tt.Texts())
		}
	}
	// The formats tell the size of the part, not of the whole video.
	o, _ := h.app.m.picked()
	whole := i18n.Size(i18n.ID, o.Size)
	if part := h.app.m.fmtSize(o); !strings.HasPrefix(part, "≈") || !h.tt.HasExactText(part) || h.tt.HasExactText(whole) {
		t.Errorf("the format tells %s of %s: %v", part, whole, h.tt.Texts())
	}
	h.shot("part-1")
	h.download()
	want := clip.Range{From: 80 * time.Second, To: 125 * time.Second}
	js := h.jobs.Snapshot()
	if len(js) != 1 || js[0].Part != want {
		t.Fatalf("queued %+v, want %v", js, want)
	}
	// The same part waits its turn; another of the same video may join it.
	if !h.tt.HasText("Masuk antrean") {
		t.Errorf("the button does not tell that the part is queued: %v", h.tt.Texts())
	}
	h.retype("Selesai", "3:00")
	h.download()
	if n := len(h.jobs.Snapshot()); n != 2 {
		t.Errorf("%d jobs, want another part queued too", n)
	}
}

func TestPartOfTheLink(t *testing.T) {
	h := partHarness(t, bunnyURL+"?t=1m20s")
	if h.tt.Checked("Potong bagian") {
		t.Fatal("a link's time turned the part on")
	}
	h.click("Potong bagian")
	h.download()
	want := clip.Range{From: 80 * time.Second, To: 635 * time.Second}
	if js := h.jobs.Snapshot(); len(js) != 1 || js[0].Part != want {
		t.Fatalf("queued %+v, want %v", js, want)
	}
}

func TestPartNeedsTimesThatFit(t *testing.T) {
	h := partHarness(t, bunnyURL)
	h.click("Potong bagian")
	for _, c := range []struct{ from, to, says string }{
		{"nanti", "2:05", "Tulis waktu seperti"},
		{"1:20", "1:75", "Tulis waktu seperti"},
		{"2:05", "1:20", "minimal 1 detik"},
		{"1:20", "1:20", "minimal 1 detik"},
		{"1:20", "11:00", "berakhir di 10:35"},
		{"1:20", "2:05", ""},
	} {
		h.retype("Mulai", c.from)
		h.retype("Selesai", c.to)
		said := c.says != "" && h.tt.HasText(c.says)
		if off := h.downloadOff(); off != (c.says != "") || off != said {
			t.Errorf("%s to %s: off %v, texts %v", c.from, c.to, off, h.tt.Texts())
		}
	}
	// Off again, the times have no say.
	h.retype("Mulai", "9:00")
	h.click("Potong bagian")
	if h.downloadOff() {
		t.Error("times that are not used hold the download back")
	}
}

func TestPartSlider(t *testing.T) {
	h := partHarness(t, bunnyURL)
	h.click("Potong bagian")
	value := func(name string) string {
		t.Helper()
		n, ok := h.tt.AccessByRole(ui.RoleSlider, name)
		if !ok {
			t.Fatalf("no knob %q", name)
		}
		return n.Value
	}
	bar, ok := h.tt.AccessByRole(ui.RoleGroup, "Bagian yang disimpan")
	if !ok {
		t.Fatal("no slider")
	}
	r := bar.Bounds
	at := func(part float32) ui.Point {
		return ui.Point{X: r.X + partKnob/2 + (r.W-partKnob)*part, Y: r.Y + r.H/2}
	}
	h.tt.Drag(at(0), at(0.25))
	h.tt.Drag(at(1), at(0.5))
	h.tt.Frame()
	from, to := value("Mulai"), value("Selesai")
	if from != "2:39" || to != "5:18" {
		t.Errorf("dragged to %s–%s, want 2:39–5:18", from, to)
	}
	h.shot("part-2")
	// The knob dragged has the focus, and the keys.
	h.tt.Key(0, ui.KeyRight)
	h.tt.Key(0, ui.KeyPageUp)
	h.tt.Frame()
	if got := value("Selesai"); got != "5:29" {
		t.Errorf("the keys moved the end to %s, want 5:29", got)
	}
	h.tt.Key(0, ui.KeyHome)
	h.tt.Frame()
	if got := value("Selesai"); got != "2:40" {
		t.Errorf("the end went to %s, want a second after the start", got)
	}
	h.tt.Key(0, ui.KeyEnd)
	h.download()
	want := clip.Range{From: 159 * time.Second, To: 635 * time.Second}
	if js := h.jobs.Snapshot(); len(js) != 1 || js[0].Part != want {
		t.Fatalf("queued %+v, want %v", js, want)
	}
}

func TestPartShowsInQueueAndHistory(t *testing.T) {
	h := newHarness(t, 1100, 700, false, settings.Defaults())
	h.tt.Frame()
	part := clip.Range{From: 80 * time.Second, To: 125 * time.Second}
	h.jobs.set([]jobs.Job{{ID: 1, Key: "k", Title: "Video", Part: part, Whole: true, State: jobs.Downloading, ETA: -1, Attempt: 1}})
	h.until("the part", func() bool { return h.tt.HasText("1:20–2:05") && h.tt.HasText("diunduh utuh, lalu dipotong") })

	hist := p4History()
	hist.entries[0].Part = part
	p := newP4Harness(t, p4Opts{hist: hist})
	p.tt.Key(ui.Cmd, ui.KeyH)
	p.until("history", func() bool { return p.tt.HasText("YouTube · MP4 · 1080p · 1:20–2:05 · 42,0 MB") })
}

// mustPart sets up a choice of its own, inside a window's thread.
func mustPart(t *testing.T, fn func(p *Part)) {
	t.Helper()
	tt := ui.NewTester(func() { fn(NewPart()) }, 100, 100)
	t.Cleanup(tt.Close)
	tt.Frame()
}

func TestPartTimes(t *testing.T) {
	const min = time.Minute
	mustPart(t, func(p *Part) {
		type get struct {
			on       bool
			from, to string
		}
		for _, c := range []struct {
			whole   time.Duration
			named   clip.Range
			set     *get
			want    clip.Range
			problem string
		}{
			{whole: min, named: clip.Range{From: 10 * time.Second, To: 20 * time.Second}, set: &get{on: true}, want: clip.Range{From: 10 * time.Second, To: 20 * time.Second}},
			// Times past the end of the video, as a link can name, are not used.
			{whole: min, named: clip.Range{From: 2 * min, To: 3 * min}, set: &get{on: true}},
			{whole: min, named: clip.Range{From: 50 * time.Second, To: 3 * min}, set: &get{on: true}, want: clip.Range{From: 50 * time.Second, To: min}},
			// A length told in whole seconds may be a little short.
			{whole: min, set: &get{true, "10", "60.4"}, want: clip.Range{From: 10 * time.Second, To: min}},
			{whole: min, set: &get{true, "", "30"}, want: clip.Range{To: 30 * time.Second}},
			{whole: min, set: &get{true, "0", "1:00"}},
			// Without a length both times come from the user.
			{set: &get{true, "10", ""}, problem: "part.format"},
			{set: &get{true, "10", "99"}, want: clip.Range{From: 10 * time.Second, To: 99 * time.Second}},
			// Too short to cut.
			{whole: time.Second, set: &get{true, "x", "y"}},
		} {
			p.Reset(c.whole, c.named)
			if r, problem := p.Range(); r.Set() || problem != "" {
				t.Errorf("%+v: %v %q while off", c, r, problem)
			}
			p.on.Set(c.set.on)
			if c.set.from != "" || c.set.to != "" {
				p.from.Set(c.set.from)
				p.to.Set(c.set.to)
			}
			if r, problem := p.Range(); r != c.want || problem != c.problem {
				t.Errorf("%+v: %v %q", c, r, problem)
			}
		}
		p.Reset(min, clip.Range{From: 15 * time.Second, To: 30 * time.Second})
		p.on.Set(true)
		if got := p.Size(4000); got != 1000 {
			t.Errorf("a quarter of 4000 bytes is %d", got)
		}
		if got := p.Size(0); got != 0 {
			t.Errorf("an unknown size gives %d", got)
		}
	})
}

func TestPartTellsOfAWholeSource(t *testing.T) {
	for _, fetcher := range []string{"", "yt-dlp"} {
		o := planner.Option{Streams: []platform.Stream{{ID: "1", Fetcher: fetcher}}}
		var p *Part
		tt := ui.NewTester(func() {
			p = NewPart()
			p.Reset(time.Minute, clip.Range{})
			p.on.Set(true)
			p.View(PartLook{Body: bodyText, Meta: metaText, Height: 40}, func() i18n.Lang { return i18n.EN }, func() (planner.Option, bool) { return o, true })
		}, 400, 400)
		tt.Frame()
		if whole := tt.HasText("sends the whole video"); whole != (fetcher != "") {
			t.Errorf("%q: whole %v, texts %v", fetcher, whole, tt.Texts())
		}
		tt.Close()
	}
}
