package main

import (
	"context"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"keepin.my.id/desktop/internal/link"
	"keepin.my.id/desktop/internal/planner"
)

// linksOf are the links in text that Keepin reads on this phone, each once and
// in their order, and how many it does not read. Android's field has one line,
// so links stand beside each other as well as below; and an app that shares a
// post may add a link to itself, which is not one to a post.
func (a *app) linksOf(text string) (links []link.Link, others int) {
	if l, err := link.ParseText(text); err == nil {
		if a.reads(l.Platform) {
			return []link.Link{l}, 0
		}
		return nil, 1
	}
	have := map[string]bool{}
	for _, u := range link.FindURLs(text) {
		l, err := link.Parse(u)
		key := u
		if err == nil {
			key = keyOf(l)
		}
		if have[key] {
			continue
		}
		have[key] = true
		if err != nil || !a.reads(l.Platform) {
			others++
			continue
		}
		links = append(links, l)
	}
	return links, others
}

// oneLink is the link text is about, as link.ParseText finds it, also beside
// others that lead to no post.
func (a *app) oneLink(text string) (link.Link, error) {
	if links, _ := a.linksOf(text); len(links) == 1 {
		return links[0], nil
	}
	return link.ParseText(text)
}

// addresses are the links as the field holds them.
func addresses(links []link.Link) []string {
	var out []string
	for _, l := range links {
		out = append(out, l.URL)
	}
	return out
}

// defaultFormat is the format the queue takes by itself, as Settings name it.
func defaultFormat(q planner.Preference) string {
	switch q {
	case planner.PrefM4A:
		return trf("Audio %s", "Audio %s", "M4A")
	case planner.PrefMP3:
		return trf("Audio %s", "Audio %s", "MP3")
	case planner.PrefOpus:
		return trf("Audio %s", "Audio %s", "WebM")
	case planner.Auto:
		return trf("Video %s", "Video %s", "MP4") + " · " + tr("Tertinggi", "Highest")
	}
	return trf("Video %s", "Video %s", "MP4") + " · " + string(q) + "p"
}

// severalShown is how many links a sheet lists.
const severalShown = 5

// askSeveral offers to queue the links, and says in which format, what is left
// out and who else sees them.
func (a *app) askSeveral(links []link.Link, others int) {
	head := trf("%d tautan ditemukan", "%d links found", len(links))
	a.sheet.show(head, func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(4, 4, 0, 4), s.Gap(10)).Children(func() {
			section(head)
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Role(ui.RoleList).Children(func() {
				for _, l := range links[:min(severalShown, len(links))] {
					ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Role(ui.RoleListItem).Children(func() {
						badge("", l.Platform.Name())
						ui.Text(strings.TrimPrefix(strings.TrimPrefix(l.URL, "https://"), "www.")).Style(mutedText(), s.Grow(1), s.Shrink(1), s.Basis(0), s.MaxLines(1), s.Ellipsis("…"))
					})
				}
				if more := len(links) - severalShown; more > 0 {
					ui.Text(trf("%d lagi", "%d more", more)).Style(mutedText())
				}
			})
			ui.Text(func() string {
				return trf("Semuanya masuk antrean dalam format bawaan: %s.", "All go to the queue in the default format: %s.", defaultFormat(planner.Preference(a.prefs.Get().Quality)))
			}).Style(mutedText())
			if others > 0 {
				ui.Text(trf("Tautan lain yang belum didukung dilewati: %d.", "Other links that are not supported are left out: %d.", others)).Style(mutedText())
			}
			if slices.ContainsFunc(links, func(l link.Link) bool { return l.Platform == link.TikTok }) {
				ui.Text(tr("Tautan TikTok dikirim ke tikwm.com untuk mencari videonya.", "TikTok links are sent to tikwm.com to find the video.")).Style(mutedText())
			}
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.PaddingTop(6)).Children(func() {
				button("secondary", nil, tr("Batal", "Cancel"), a.sheet.close).Style(s.Grow(1))
				button("primary", nil, tr("Unduh semua", "Download all"), func() {
					a.sheet.close()
					a.queueSeveral(links)
				}).Style(s.Grow(1))
			})
		})
	})
}

// queueSeveral queues the links and shows the queue, where each is found and
// downloaded in its turn.
func (a *app) queueSeveral(links []link.Link) {
	sum := a.queue.AddLines(link.Lines(strings.Join(addresses(links), "\n")), planner.Preference(a.prefs.Peek().Quality), a.dir)
	a.clear()
	a.page.Set(pageQueue)
	a.toast(trf("%d tautan masuk antrean.", "%d links added to the queue.", sum.Queued), "", nil)
	go func() { _ = a.phone.AskNotifications(context.Background()) }()
}
