package ui

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"keepin.my.id/desktop/internal/components"
	"keepin.my.id/desktop/internal/i18n"
	"keepin.my.id/desktop/internal/settings"
	"keepin.my.id/desktop/internal/update"
)

func linuxHarness(t *testing.T, w, h float32, up *fakeUpdates, lang string, o *opened) *harness {
	t.Helper()
	if err := RegisterFonts(); err != nil {
		t.Fatal(err)
	}
	st := settings.Defaults()
	st.Language = lang
	hs := &harness{t: t, looker: &fakeLooker{}, jobs: &fakeJobs{}}
	d := Deps{Looker: hs.looker, Jobs: hs.jobs, Settings: &settings.Store{Path: filepath.Join(t.TempDir(), "settings.json")}, Initial: st,
		DefaultDir: "/home/anda/Unduhan/Keepin", Version: "0.6.0-test", Updates: up, OpenURL: o.open, Linux: true}
	hs.tt = ui.NewTesterWith(View(d, func(a *App) { hs.app = a }, nil), w, h, ui.TesterOptions{Now: p4Now})
	t.Cleanup(hs.tt.Close)
	hs.tt.Frame()
	return hs
}

// On Linux an update found by itself is told of with the way to its page;
// nothing is downloaded nor said to be, there and in Settings.
func TestLinuxIsToldOfAnUpdate(t *testing.T) {
	const title, page = "Keepin 0.6.0 tersedia", "Buka halaman rilis"
	up, o := &fakeUpdates{on: true, offer: offer060()}, &opened{}
	h := linuxHarness(t, 960, 680, up, "id", o)
	h.app.AutoCheck(true)
	h.until("banner", func() bool { return h.banner(title) && h.app.m.updBusy.Peek() == "" })
	if got := h.tt.Announcements(); !slices.Equal(got, []string{title}) {
		t.Errorf("announced %q", got)
	}
	never := func(where string) {
		t.Helper()
		for _, name := range []string{"Unduh pembaruan", "Mulai ulang sekarang", "Catatan rilis"} {
			if _, ok := h.tt.AccessNamed(name); ok {
				t.Errorf("%s offers %q", where, name)
			}
		}
		if s := strings.Join(h.tt.Texts(), "\n"); strings.Contains(s, "21,0 MB") {
			t.Errorf("%s tells the size of a download it does not make", where)
		}
	}
	never("the banner")
	h.tabTo(page)
	h.tt.Key(0, ui.KeyEnter)
	h.app.m.seeUpdate()
	h.until("settings", func() bool { return h.tt.HasText("Periksa pembaruan otomatis") })
	h.hasAll(title + " · Unduh dari halaman rilis")
	never("Settings")
	if err := h.tt.Click(page); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(o.urls, []string{bannerNotes, bannerNotes}) {
		t.Errorf("opened %q", o.urls)
	}
	h.app.m.goTo(scrDownload)
	h.until("banner again", func() bool { return h.banner(title) })
	if err := h.tt.Click(bannerClose); err != nil {
		t.Fatal(err)
	}
	h.until("closed", func() bool { return !h.banner(title) })
	if _, n := up.count(); n != 0 {
		t.Errorf("%d downloads", n)
	}
}

// A manifest without a page leads to all releases, and a browser that does
// not open is said.
func TestLinuxReleasePage(t *testing.T) {
	plain := offer060()
	plain.Notes = ""
	o := &opened{err: errors.New("no browser")}
	h := linuxHarness(t, 960, 680, &fakeUpdates{on: true, st: update.State{Available: plain}}, "en", o)
	if err := h.tt.Click("Open the release page"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(o.urls, []string{releasesPage}) {
		t.Errorf("opened %q", o.urls)
	}
	h.until("failure", func() bool { return h.tt.HasText("The release notes could not be opened in the browser.") })
}

// In every language the banner fits the smallest window.
func TestLinuxBannerFitsTheSmallestWindow(t *testing.T) {
	for _, language := range i18n.Languages() {
		l := language.Lang
		h := linuxHarness(t, 560, 420, &fakeUpdates{on: true, st: update.State{Available: offer060()}}, string(l), &opened{})
		if !h.banner(i18n.F(l, "update.told.title", "0.6.0")) {
			continue // it gives way to the link field, as Windows' does
		}
		if r, ok := h.tt.Find(i18n.T(l, "update.told.page")); !ok || r.X < 0 || r.X+r.W > 560 {
			t.Errorf("%s: the button is at %+v, %v", l, r, ok)
		}
	}
}

func TestLinuxNamesItsOwnPlayerAndComponents(t *testing.T) {
	f := newFakePlayback()
	h := newP4Harness(t, p4Opts{jobs: picJobs(), pics: somePictures(), play: func(string) error { return nil }, edit: func(d *Deps) {
		d.Playback = func(string) (Playback, error) { return f, nil }
		d.Linux = true
	}})
	h.goQueue()
	h.tt.Click("Pratinjau Kelas keramik.mp4")
	h.until("preview", func() bool { return h.has("Putar") })
	h.tt.Click("Putar")
	f.err.Set(errors.New("no decoder"))
	h.until("why", func() bool { return strings.Contains(strings.Join(h.tt.Texts(), "\n"), "plugin GStreamer") })
	if s := strings.Join(h.tt.Texts(), "\n"); strings.Contains(s, "Windows") {
		t.Error("Windows is named on Linux")
	}

	h, comps := newToolHarness(t, 960, 760, false, settings.Defaults())
	rels, err := components.ManifestFor("linux", "arm64")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rels {
		comps.set(r.Name, func(s *components.Status) { s.Release = r })
	}
	h.search(tiktokURL)
	h.until("prompt", func() bool { return strings.Contains(strings.Join(h.tt.Texts(), "\n"), " · Linux ARM64") })
}
