package ytdlp

import (
	"context"
	"encoding/base64"
	"net/http"
	"slices"
	"strings"
	"testing"

	"keepin.my.id/desktop/internal/apperr"
	"keepin.my.id/desktop/internal/components"
	"keepin.my.id/desktop/internal/platform"
	"keepin.my.id/desktop/internal/platform/webpage/webpagetest"
)

const (
	slidesID  = "7311111111111111111"
	slidesAsk = "https://www.tiktok.com/@someone/video/" + slidesID
	// What TikTok's page holds of a slideshow, cut down to what is read.
	slidesPage = `<html><script id="__UNIVERSAL_DATA_FOR_REHYDRATION__" type="application/json">{"__DEFAULT_SCOPE__":{"webapp.app-context":{},
"webapp.video-detail":{"statusCode":0,"itemInfo":{"itemStruct":{"id":"7311111111111111111","desc":"Tiga  foto","author":{"nickname":"","uniqueId":"someone"},
"video":{"id":"","duration":0,"playAddr":""},"imagePost":{"title":"x","images":[
{"imageURL":{"urlList":["https://p16-sign.tiktokcdn-us.com/tos/one~tplv.webp?x=1","https://p19-sign.tiktokcdn-us.com/tos/one~tplv.jpeg?x=1"]},"imageWidth":1080,"imageHeight":1920},
{"imageURL":{"urlList":["https://evil.example/two.jpeg","https://p16-sign.tiktokcdn-us.com/tos/two~tplv.webp?x=1"]},"imageWidth":1080,"imageHeight":1350}]}}}}}}</script></html>`
	// yt-dlp's answer then: the music alone.
	slidesJSON = `{"_type":"video","id":"7311111111111111111","title":"Tiga foto","webpage_url":"` + slidesAsk + `",
"formats":[{"format_id":"audio","url":"https://sf16.tiktokcdn.com/song.m4a","protocol":"https","ext":"m4a","vcodec":"none","acodec":"aac"}]}`
)

// shown is a run's output with the pages it read, as yt-dlp 2026.12.12
// prints it.
func shown(json string, pages ...string) string {
	out := "[TikTok] Extracting URL: https://www.tiktok.com/x\n[TikTok] 1: Downloading webpage\n"
	for _, p := range pages {
		out += "[TikTok] Dumping request to https://www.tiktok.com/x\n" + base64.StdEncoding.EncodeToString([]byte(p)) + "\n"
	}
	return out + json + "\n"
}

func TestTikTokSlideshow(t *testing.T) {
	const wait = "<html>Please wait...</html>"
	for name, r := range map[string]*fakeRunner{
		"with its music": {json: map[string]string{slidesAsk: shown(slidesJSON, wait, slidesPage)}},
		"no format": {json: map[string]string{slidesAsk: shown("", slidesPage)}, exit: map[string]int{slidesAsk: 1},
			err: map[string]string{slidesAsk: "ERROR: [TikTok] " + slidesID + ": No video formats found!"}},
	} {
		for _, raw := range []string{"https://www.tiktok.com/@someone/photo/" + slidesID, "https://tiktok.com/@someone/photo/" + slidesID, slidesAsk} {
			m, err := client(r, nil, components.YtDlp).Fetch(context.Background(), parse(t, raw))
			if err != nil {
				t.Fatal(name, raw, err)
			}
			if m.ID != slidesID || m.Title != "Tiga foto" || m.Author != "someone" || m.PageURL != raw || m.Route != Route || len(m.Streams) != 2 || m.Photos() != 2 {
				t.Fatalf("%s: %+v", name, m)
			}
			one, two := m.Streams[0], m.Streams[1]
			if one.URL != "https://p19-sign.tiktokcdn-us.com/tos/one~tplv.jpeg?x=1" || one.Container != platform.Picture || one.Height != 1920 ||
				!strings.Contains(two.URL, "/two~tplv.webp") || one.Fetcher != "" {
				t.Errorf("%s: %+v", name, m.Streams)
			}
		}
		if args := r.calls[0].Args; !slices.Contains(args, "--dump-pages") || slices.Contains(args, "--write-pages") {
			t.Errorf("args %v", args)
		}
	}
}

// Pages without a slideshow, of another post or of another shape change
// nothing: a video stays a video, and a slideshow that cannot be read ends as
// before.
func TestPagesWithoutPictures(t *testing.T) {
	video := strings.ReplaceAll(tiktokJSON, "\n", "")
	page := "https://www.tiktok.com/@someone/video/7059698374567611694"
	r := &fakeRunner{json: map[string]string{page: shown(video, `<html>"imagePost" is a word here</html>`, slidesPage)}}
	m, err := client(r, nil, components.YtDlp).Fetch(context.Background(), parse(t, page))
	if err != nil || m.Photos() != 0 || len(m.Streams) == 0 {
		t.Fatalf("%+v, %v", m, err)
	}
	foreign := strings.ReplaceAll(slidesPage, "p16-sign.tiktokcdn-us.com", "evil.example")
	for name, p := range map[string]string{"another server": foreign, "another shape": strings.Replace(slidesPage, `"images":[`, `"images":7,"x":[`, 1), "cut": slidesPage[:len(slidesPage)-60]} {
		r := &fakeRunner{json: map[string]string{slidesAsk: shown(slidesJSON, p)}}
		if m, err := client(r, nil, components.YtDlp).Fetch(context.Background(), parse(t, slidesAsk)); !apperr.Is(err, apperr.NoFormat) {
			t.Errorf("%s: %+v, %v", name, m, err)
		}
	}
}

// yt-dlp gives up on a short link of a slideshow: Keepin follows it.
func TestShortLinkOfASlideshow(t *testing.T) {
	const short = "https://vm.tiktok.com/ZMabc123/"
	to := "https://www.tiktok.com/@someone/photo/" + slidesID + "?_r=1"
	hc := &http.Client{}
	srv := webpagetest.Serve(t, hc, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, to, http.StatusFound)
	})
	r := &fakeRunner{json: map[string]string{slidesAsk: shown(slidesJSON, slidesPage)}, exit: map[string]int{short: 1},
		err: map[string]string{short: "ERROR: No suitable extractor found for URL https://www.tiktok.com/@someone/photo/1"}}
	c := client(r, nil, components.YtDlp)
	c.HTTP = hc
	m, err := c.Fetch(context.Background(), parse(t, short))
	if err != nil || m.Photos() != 2 || m.PageURL != short {
		t.Fatalf("%+v, %v", m, err)
	}
	for _, to = range []string{"https://www.tiktok.com/@someone/live", "https://evil.example/@a/photo/1", slidesAsk} {
		r.calls = nil
		if _, err := c.Fetch(context.Background(), parse(t, short)); !apperr.Is(err, apperr.NoVideo) || len(r.calls) != 1 {
			t.Errorf("%s: %v after %d runs", to, err, len(r.calls))
		}
	}
	if srv.Hosts()["evil.example"] {
		t.Error("a foreign host was asked")
	}
}
