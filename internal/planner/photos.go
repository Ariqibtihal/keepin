package planner

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"keepin.my.id/desktop/internal/platform"
)

// Photo is the option of a post of pictures: one download, saved as one
// file per picture, and one more for the clip of a live photo.
const Photo Kind = "photo"

// Pictures is that option's container. Each file's type is its own.
const Pictures Container = "picture"

// allPhotos is the ID of the option of every picture. One of some adds
// their numbers: "photos-1.3.5".
const allPhotos = "photos"

// photos returns the option of a post's pictures, false for a video.
func photos(streams []platform.Stream) (Option, bool) {
	o := Option{ID: allPhotos, Kind: Photo, Container: Pictures}
	for _, s := range streams {
		if s.Photo > 0 {
			o.Streams = append(o.Streams, s)
		}
	}
	if len(o.Streams) == 0 {
		return Option{}, false
	}
	o.Size, o.SizeEstimated = size(o.Streams, 0)
	return o, true
}

// Photos are the numbers of the pictures o saves, in the post's order, nil
// for a video or a sound.
func (o *Option) Photos() []int {
	if o.Kind != Photo {
		return nil
	}
	var out []int
	for _, s := range o.Streams {
		if !slices.Contains(out, s.Photo) {
			out = append(out, s.Photo)
		}
	}
	return out
}

// Clips counts the clips of live photos that o saves.
func (o *Option) Clips() int {
	n := 0
	for _, s := range o.Streams {
		if o.Kind == Photo && s.Container != platform.Picture {
			n++
		}
	}
	return n
}

// Pick returns the option of the pictures of o whose numbers are in
// numbers, with their clips: o itself for all of them, false for none.
func (o Option) Pick(numbers []int) (Option, bool) {
	all := o.Photos()
	var chosen []string
	for _, n := range all {
		if slices.Contains(numbers, n) {
			chosen = append(chosen, strconv.Itoa(n))
		}
	}
	switch len(chosen) {
	case 0:
		return Option{}, false
	case len(all):
		return o, true
	}
	some := o
	some.ID = allPhotos + "-" + strings.Join(chosen, ".")
	some.Streams = nil
	for _, s := range o.Streams {
		if slices.Contains(numbers, s.Photo) {
			some.Streams = append(some.Streams, s)
		}
	}
	some.Size, some.SizeEstimated = size(some.Streams, 0)
	return some, true
}

// findPhotos finds the pictures a job chose, by its option's ID, in a new
// reading of the post. A post that lost one of them does not offer it.
func findPhotos(opts []Option, id string) (Option, bool) {
	rest, ok := strings.CutPrefix(id, allPhotos+"-")
	if !ok {
		return Option{}, false
	}
	var numbers []int
	for _, s := range strings.Split(rest, ".") {
		n, err := strconv.Atoi(s)
		if err != nil {
			return Option{}, false
		}
		numbers = append(numbers, n)
	}
	for _, o := range opts {
		if o.Kind != Photo {
			continue
		}
		if some, ok := o.Pick(numbers); ok && len(some.Photos()) == len(numbers) {
			return some, true
		}
	}
	return Option{}, false
}

func photoLabel(o *Option) string {
	s := fmt.Sprintf("Foto × %d", len(o.Photos()))
	if n := o.Clips(); n > 0 {
		s += fmt.Sprintf(" · Klip × %d", n)
	}
	return s
}
