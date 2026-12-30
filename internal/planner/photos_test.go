package planner

import (
	"fmt"
	"testing"

	"keepin.my.id/desktop/internal/apperr"
	"keepin.my.id/desktop/internal/platform"
)

func post() *platform.Media {
	return &platform.Media{Streams: platform.PhotoStreams([]platform.Photo{
		{URL: "https://a/1.jpeg"}, {URL: "https://a/2.jpeg", Clip: "https://a/2.mp4"}, {URL: "https://a/3.jpeg"}})}
}

func TestPostOfPicturesIsOneOption(t *testing.T) {
	opts := Options(post())
	if len(opts) != 1 {
		t.Fatalf("%d options", len(opts))
	}
	o := opts[0]
	if o.ID != "photos" || o.Kind != Photo || len(o.Streams) != 4 || fmt.Sprint(o.Photos()) != "[1 2 3]" || o.Clips() != 1 {
		t.Fatalf("%+v", o)
	}
	for _, p := range []Preference{Auto, Up1080, Up480} {
		if got, err := Choose(opts, p); err != nil || got.ID != "photos" {
			t.Errorf("%s: %+v, %v", p, got, err)
		}
	}
	// A sound that is not there is never silently replaced.
	if _, err := Choose(opts, PrefMP3); !apperr.Is(err, apperr.NoFormat) {
		t.Errorf("mp3: %v", err)
	}
	if v := (Option{Kind: Video}); v.Photos() != nil || v.Clips() != 0 {
		t.Error("a video has pictures")
	}
}

func TestPickPictures(t *testing.T) {
	opts := Options(post())
	some, ok := opts[0].Pick([]int{3, 2, 9})
	if !ok || some.ID != "photos-2.3" || len(some.Streams) != 3 || some.Streams[0].ID != "2" || some.Streams[1].ID != "2v" || some.Clips() != 1 {
		t.Fatalf("%+v", some)
	}
	if len(opts[0].Streams) != 4 {
		t.Error("the choice changed the option it was made from")
	}
	if all, ok := opts[0].Pick([]int{1, 2, 3}); !ok || all.ID != "photos" {
		t.Errorf("all: %+v", all)
	}
	if _, ok := opts[0].Pick(nil); ok {
		t.Error("nothing was chosen")
	}
	// The same pictures in a new reading, and none of another post's.
	for id, want := range map[string]bool{"photos-2.3": true, "photos": true, "photos-1": true, "photos-3.4": false, "photos-": false, "photos-x": false, "v720-h264": false} {
		got, ok := FindAgain(Options(post()), id)
		if ok != want || ok && got.ID != id {
			t.Errorf("%s: %v %q", id, ok, got.ID)
		}
	}
}
