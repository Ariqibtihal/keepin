package douyin

import (
	"net/http"
	"net/url"
	"time"

	"keepin.my.id/desktop/internal/apperr"
	"keepin.my.id/desktop/internal/link"
	"keepin.my.id/desktop/internal/platform"
	"keepin.my.id/desktop/internal/platform/webpage"
)

// image is one picture of a post.
type image struct {
	URI string `json:"uri"`
	// URLs are the same picture on several servers and in several types.
	// Its marked copies stand apart, in download_url_list, which is not read.
	URLs   []string `json:"url_list"`
	Width  int      `json:"width"`
	Height int      `json:"height"`
	// Video is the clip of a live photo. The page gives it for some posts
	// only.
	Video struct {
		Play struct {
			URI  string   `json:"uri"`
			URLs []string `json:"url_list"`
		} `json:"play_addr"`
	} `json:"video"`
}

// kind is the share page of l's post: a post of pictures has its own.
func kind(l link.Link) string {
	if m := shared.FindStringSubmatch(l.URL); m != nil {
		return m[1]
	}
	return "video"
}

// photos are the pictures of a post, with the clips of its live photos.
func (c *Client) photos(l link.Link, post *item) (*platform.Media, error) {
	header := http.Header{"User-Agent": {webpage.Phone}}
	var list []platform.Photo
	for _, i := range post.Images {
		p := platform.Photo{URL: webpage.Picture(i.URLs, c.PictureAllowed), Width: i.Width, Height: i.Height, Clip: c.clip(i), Key: i.URI,
			Header: header, ClipHeader: header}
		if p.URL == "" {
			return nil, apperr.New(apperr.NoFormat, "a picture's server is not one of Douyin's")
		}
		list = append(list, p)
	}
	return &platform.Media{
		Platform: string(l.Platform), ID: post.ID, PageURL: l.URL,
		Title: webpage.Title(post.Text, "Douyin "+post.ID), Author: post.Author.Name,
		Thumbnails: platform.PhotoThumbnails(list), Streams: platform.PhotoStreams(list), FetchedAt: time.Now(),
	}, nil
}

// clip is the address of a live photo's clip, asked for as a video's file,
// which bears no mark.
func (c *Client) clip(i image) string {
	if uri := i.Video.Play.URI; videoID.MatchString(uri) {
		q := url.Values{"video_id": {uri}, "ratio": {"1080p"}, "line": {"0"}}
		return c.Files + "?" + q.Encode()
	}
	for _, raw := range i.Video.Play.URLs {
		if u, err := url.Parse(raw); err == nil && onDouyin(u) == nil {
			return raw
		}
	}
	return ""
}
