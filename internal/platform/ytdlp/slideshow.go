package ytdlp

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"keepin.my.id/desktop/internal/apperr"
	"keepin.my.id/desktop/internal/link"
	"keepin.my.id/desktop/internal/platform"
	"keepin.my.id/desktop/internal/platform/webpage"
)

// yt-dlp reads a TikTok slideshow's page but leaves its pictures out of the
// answer. So it is asked to show the pages it reads, and the pictures are
// taken from there: nothing more is asked of TikTok. The pages stay in
// memory, like the answer.

// showPages has yt-dlp print each page it reads, as base64 on a line of its
// own before the answer.
var showPages = []string{"--no-quiet", "--dump-pages"}

// tiktokFiles are the servers of TikTok's pictures.
var tiktokFiles = []string{"tiktokcdn.com", "tiktokcdn-us.com", "tiktokcdn-eu.com", "tiktokv.com", "tiktokv.us", "tiktokv.eu", "tiktok.com"}

// videoAddress is the address yt-dlp knows a TikTok post by: it takes no
// /photo/ link, but the site shows the same post under /video/.
func videoAddress(l link.Link) string {
	u, err := url.Parse(l.URL)
	if err != nil || !strings.Contains(u.Path, "/photo/") {
		return l.URL
	}
	u.Host, u.Path = "www.tiktok.com", strings.Replace(u.Path, "/photo/", "/video/", 1)
	return u.String()
}

// answer is yt-dlp's JSON, without the lines it told of its work before.
func answer(out []byte) []byte {
	if i := bytes.Index(out, []byte("\n{")); i >= 0 && !bytes.HasPrefix(out, []byte("{")) {
		return out[i+1:]
	}
	return out
}

// pageData is what a TikTok page tells its own script of the post.
type pageData struct {
	Scope struct {
		Detail struct {
			Info struct {
				Item struct {
					ID     string `json:"id"`
					Text   string `json:"desc"`
					Author struct {
						Name string `json:"nickname"`
						User string `json:"uniqueId"`
					} `json:"author"`
					Post struct {
						Images []struct {
							Address struct {
								URLs []string `json:"urlList"`
							} `json:"imageURL"`
							Width  int `json:"imageWidth"`
							Height int `json:"imageHeight"`
						} `json:"images"`
					} `json:"imagePost"`
				} `json:"itemStruct"`
			} `json:"itemInfo"`
		} `json:"webapp.video-detail"`
	} `json:"__DEFAULT_SCOPE__"`
}

// slideshow reads the pictures of l's post out of the pages yt-dlp showed,
// nil when there are none: a video, or pages of another shape.
func slideshow(out []byte, l link.Link) *platform.Media {
	for line := range bytes.Lines(out) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] == '[' || line[0] == '{' {
			continue // what it does, and the answer
		}
		page := make([]byte, base64.StdEncoding.DecodedLen(len(line)))
		n, err := base64.StdEncoding.Decode(page, line)
		if err != nil || !bytes.Contains(page[:n], []byte(`"imagePost"`)) {
			continue
		}
		if m := picturesOf(page[:n], l); m != nil {
			return m
		}
	}
	return nil
}

func picturesOf(page []byte, l link.Link) *platform.Media {
	_, rest, ok := bytes.Cut(page, []byte(`id="__UNIVERSAL_DATA_FOR_REHYDRATION__"`))
	if !ok {
		return nil
	}
	_, rest, _ = bytes.Cut(rest, []byte(">"))
	var data pageData
	if json.NewDecoder(bytes.NewReader(rest)).Decode(&data) != nil {
		return nil
	}
	item := data.Scope.Detail.Info.Item
	if item.ID == "" || l.ID != "" && item.ID != l.ID {
		return nil
	}
	var list []platform.Photo
	for _, i := range item.Post.Images {
		p := platform.Photo{Width: i.Width, Height: i.Height,
			URL: webpage.Picture(i.Address.URLs, func(u *url.URL) bool { return webpage.OnHost(u, tiktokFiles...) })}
		if p.URL == "" {
			return nil // some of the pictures are not the post
		}
		list = append(list, p)
	}
	if len(list) == 0 {
		return nil
	}
	return &platform.Media{
		Platform: string(l.Platform), ID: item.ID, PageURL: l.URL,
		Title: webpage.Title(item.Text, "TikTok "+item.ID), Author: cmp.Or(item.Author.Name, item.Author.User),
		Thumbnails: platform.PhotoThumbnails(list), Streams: platform.PhotoStreams(list), FetchedAt: time.Now(), Route: Route,
	}
}

// shortSlideshow reads a short link that leads to a slideshow. yt-dlp follows
// it to a /photo/ link and gives up with failed, which stays the reason for
// any other post.
func (c *Client) shortSlideshow(ctx context.Context, exe string, l link.Link, deadline time.Time, failed error) (*platform.Media, error) {
	hc := *cmp.Or(c.HTTP, http.DefaultClient)
	hc.CheckRedirect = func(req *http.Request, _ []*http.Request) error {
		if webpage.OnHost(req.URL, "tiktok.com") {
			return nil
		}
		return apperr.New(apperr.Unsupported, "the link led away from TikTok")
	}
	at, err := webpage.Resolve(ctx, &hc, l, map[string]string{"User-Agent": webpage.Desktop})
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case err != nil || !strings.Contains(at.URL, "/photo/"):
		return nil, failed
	}
	m, err := c.attempt(ctx, exe, nil, at, "", "", deadline)
	if err != nil {
		return nil, err
	}
	m.PageURL = l.URL
	return m, nil
}
