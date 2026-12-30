package rednote

import (
	"time"

	"keepin.my.id/desktop/internal/apperr"
	"keepin.my.id/desktop/internal/link"
	"keepin.my.id/desktop/internal/platform"
	"keepin.my.id/desktop/internal/platform/webpage"
)

// image is one picture of a post, and the clip of a live photo.
type image struct {
	URL    string `json:"url"`
	ID     string `json:"fileId"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	// Sizes are the same picture for each place the site shows it at.
	Sizes []struct {
		URL string `json:"url"`
	} `json:"infoList"`
	Stream struct {
		H264 []stream `json:"h264"`
		H265 []stream `json:"h265"`
	} `json:"stream"`
}

// photos are the pictures of a post.
func photos(l link.Link, n note) (*platform.Media, error) {
	var list []platform.Photo
	for _, i := range n.Images {
		raws := []string{i.URL}
		for k := len(i.Sizes) - 1; k >= 0; k-- { // the full view comes last
			raws = append(raws, i.Sizes[k].URL)
		}
		p := platform.Photo{URL: webpage.Allowed(raws, media...), Width: i.Width, Height: i.Height, Key: i.ID}
		if p.URL == "" {
			return nil, apperr.New(apperr.NoFormat, "a picture's server is not one of RedNote's")
		}
		// H.264 plays everywhere.
		for _, s := range append(i.Stream.H264, i.Stream.H265...) {
			if p.Clip = webpage.Allowed(append([]string{s.URL}, s.Backup...), media...); p.Clip != "" {
				break
			}
		}
		list = append(list, p)
	}
	if len(list) == 0 {
		return nil, apperr.New(apperr.NoVideo, "the post holds only text")
	}
	return &platform.Media{
		Platform: string(l.Platform), ID: n.ID, PageURL: l.URL, Title: n.title(), Author: n.User.Name,
		Thumbnails: platform.PhotoThumbnails(list), Streams: platform.PhotoStreams(list), FetchedAt: time.Now(),
	}, nil
}
