package platform

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
)

// Picture is the Container of a post's picture. Its real type (JPEG, WebP,
// PNG, HEIC) is read from the file, as sites name it loosely.
const Picture = "picture"

// Photo is one picture of a post, as a reader found it.
type Photo struct {
	URL           string
	Width, Height int
	// Clip is the address of the short clip of a live photo, "" for none.
	Clip string
	// Key names the picture in every reading of the post, whatever its
	// address of the moment; "" takes the file's name in URL.
	Key string
	// Header is what the picture's server asks for beside its address, and
	// ClipHeader the clip's.
	Header, ClipHeader http.Header
}

// PhotoStreams are the streams of a post's pictures, in the post's order:
// "1" is the first picture and "1v" its clip.
func PhotoStreams(photos []Photo) []Stream {
	var out []Stream
	for i, p := range photos {
		n := strconv.Itoa(i + 1)
		mark := identity(p)
		out = append(out, Stream{ID: n, URL: p.URL, Header: p.Header, Container: Picture,
			Width: p.Width, Height: p.Height, Identity: mark, Photo: i + 1})
		if p.Clip != "" {
			out = append(out, Stream{ID: n + "v", URL: p.Clip, Header: p.ClipHeader, Container: "mp4",
				Width: p.Width, Height: p.Height, Identity: mark + "v", Photo: i + 1})
		}
	}
	return out
}

// identity marks a picture across readings. It is a digest: nothing of an
// address is kept with the queue.
func identity(p Photo) string {
	key := p.Key
	if key == "" {
		if u, err := url.Parse(p.URL); err == nil {
			// What follows the name is how the site scaled it.
			key, _, _ = strings.Cut(path.Base(u.Path), "~")
			key, _, _ = strings.Cut(key, "!")
		}
	}
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:8])
}

// Photos counts the pictures of a post, 0 for a video.
func (m *Media) Photos() int {
	n := 0
	for _, s := range m.Streams {
		n = max(n, s.Photo)
	}
	return n
}

// PhotoThumbnails are the pictures that stand for the post: its first ones.
func PhotoThumbnails(photos []Photo) []Thumbnail {
	var out []Thumbnail
	for _, p := range photos[:min(len(photos), 3)] {
		out = append(out, Thumbnail{URL: p.URL, Width: max(p.Width, 1), Height: max(p.Height, 1)})
	}
	return out
}
