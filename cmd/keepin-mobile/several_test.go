package main

import (
	"context"
	"testing"
	"time"

	"keepin.my.id/desktop/internal/apperr"
	"keepin.my.id/desktop/internal/engine"
	"keepin.my.id/desktop/internal/jobs"
	"keepin.my.id/desktop/internal/link"
	"keepin.my.id/desktop/internal/planner"
	"keepin.my.id/desktop/internal/settings"
)

func TestLinksOf(t *testing.T) {
	a, _ := start(t, t.TempDir(), &fakeEngine{}, &fakePhone{})
	const tiktok, reel = "https://vt.tiktok.com/ZS123abc/", "https://www.instagram.com/reel/Cabc123/"
	for _, c := range []struct {
		name, text    string
		links, others int
	}{
		{"nothing", "halo", 0, 0},
		{"one", watch, 1, 0},
		{"without its scheme", "youtu.be/aaaaaaaaaaa", 1, 0},
		{"lines", watch + "\n" + tiktok + "\r\n\n" + reel, 3, 0},
		{"as Android's field puts them", watch + " " + tiktok, 2, 0},
		{"the same video twice", watch + "\nhttps://youtu.be/aaaaaaaaaaa", 1, 0},
		{"with one that is not read", watch + " https://example.com/a " + tiktok, 2, 1},
		{"shared by TikTok Lite", "Check this out! " + tiktok + " This post is shared via TikTok Lite. Download TikTok Lite to enjoy more posts: https://www.tiktok.com/tiktoklite", 1, 1},
	} {
		links, others := a.linksOf(c.text)
		if len(links) != c.links || others != c.others {
			t.Errorf("%s: %d links and %d others, want %d and %d", c.name, len(links), others, c.links, c.others)
		}
	}
}

// Several links pasted or shared are offered together and then found and
// downloaded in the queue, in the settings' format. One link beside another
// that leads to no post is looked up as before.
func TestSeveralLinks(t *testing.T) {
	looks := make(chan struct{}, 10)
	e := &fakeEngine{look: func(context.Context) (*engine.Lookup, error) {
		looks <- struct{}{}
		return nil, apperr.New(apperr.Unavailable, "test")
	}}
	for _, how := range []string{"paste", "share"} {
		t.Run(how, func(t *testing.T) {
			a, tt := start(t, t.TempDir(), e, &fakePhone{})
			a.set(func(p *settings.Settings) { p.Quality = string(planner.Up720) })
			a.page.Set(pageSettings)
			text := watch + "\nhttps://vt.tiktok.com/ZS123abc/\nhttps://example.com/a"
			if how == "paste" {
				a.paste(text)
			} else {
				a.share(text)
			}
			settled(t, tt, "2 tautan ditemukan")
			for _, want := range []string{"Semuanya masuk antrean dalam format bawaan: Video MP4 · 720p.", "Tautan lain yang belum didukung dilewati: 1.",
				"Tautan TikTok dikirim ke tikwm.com untuk mencari videonya.", "youtube.com/watch?v=aaaaaaaaaaa"} {
				if !tt.HasText(want) {
					t.Errorf("no %q; shown: %q", want, tt.Texts())
				}
			}
			if len(a.queue.Snapshot()) != 0 || len(looks) != 0 {
				t.Fatal("something was looked up or queued unasked")
			}
			click(t, tt, "Batal")
			until(t, tt, "closed", func() bool { return !a.sheet.open.Peek() })
			tt.Advance(time.Second)
			click(t, tt, "Cari") // the links are still in the field
			settled(t, tt, "Unduh semua")
			keyboard := false
			a.fieldSet = func(text string, busy, focus bool) { keyboard = focus || keyboard && text != "" && !busy }
			click(t, tt, "Unduh semua")
			until(t, tt, "the queue", func() bool { return a.page.Peek() == pageQueue && len(a.queue.Snapshot()) == 2 && len(looks) == 2 })
			<-looks
			<-looks
			js := a.queue.Snapshot()
			if js[0].Platform != string(link.YouTube) || js[1].Platform != string(link.TikTok) || js[0].Dir != a.dir {
				t.Errorf("queued %+v", js)
			}
			if keyboard {
				t.Error("the keyboard came up over the queue")
			}
			if a.input.Peek() != "" || !tt.HasText("2 tautan masuk antrean.") {
				t.Errorf("field %q; shown: %q", a.input.Peek(), tt.Texts())
			}
		})
	}

	found := make(chan struct{}, 1)
	a, tt := start(t, t.TempDir(), &fakeEngine{look: func(context.Context) (*engine.Lookup, error) { found <- struct{}{}; return video(), nil }}, &fakePhone{})
	a.share("Lihat ini " + watch + " dari https://example.com/aplikasi")
	until(t, tt, "the result", func() bool { return a.lookup.Peek() != nil })
	if a.sheet.open.Peek() || a.input.Peek() != watch || len(found) != 1 {
		t.Errorf("field %q, %d searches", a.input.Peek(), len(found))
	}
}

// Only work under way has a bar that runs to and fro. One of an unknown size
// did so, too, where Keepin had stopped it or waited for the user.
func TestBarOfAStoppedJobStandsStill(t *testing.T) {
	for _, st := range []jobs.State{jobs.Waiting, jobs.NeedsAction, jobs.Paused, jobs.WaitingNetwork, jobs.Failed} {
		if got := bar(jobs.Job{State: st}); got != 0 {
			t.Errorf("%s: %v", st, got)
		}
		if got := bar(jobs.Job{State: st, Done: 1, Total: 4}); got != 0.25 {
			t.Errorf("%s, a quarter done: %v", st, got)
		}
	}
	for _, st := range []jobs.State{jobs.Looking, jobs.Downloading, jobs.Verifying} {
		if got := bar(jobs.Job{State: st}); got != -1 {
			t.Errorf("%s: %v", st, got)
		}
	}
}
