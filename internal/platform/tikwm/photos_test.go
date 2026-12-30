package tikwm

import (
	"context"
	"strings"
	"testing"

	"keepin.my.id/desktop/internal/link"
	"keepin.my.id/desktop/internal/platform"
)

func TestSlideshow(t *testing.T) {
	const images = `"images":["%s/one~tplv.jpeg?sig=1","%s/two~tplv.jpeg"]`
	for live, clips := range map[string]int{
		``:                                      0,
		`,"live_images":["","%s/two.mp4"]`:      1,
		`,"live_images":[null,"%s/two.mp4"]`:    1,
		`,"live_images":["%s/two.mp4"]`:         0, // whose clip it is, is not told
		`,"live_images":true`:                   0,
		`,"live_images":["","https://evil/a"]`:  0,
		`,"live_images":[{"url":"%s/one.mp4"}]`: 0,
	} {
		s := serve(t, strings.Replace(good, `"duration":3`, `"duration":3,`+images+live, 1))
		l, err := link.Parse("https://www.tiktok.com/@a/photo/7311111111111111111")
		if err != nil {
			t.Fatal(err)
		}
		m, err := s.Fetch(context.Background(), l)
		if err != nil {
			t.Fatal(live, err)
		}
		// Never the music alone, nor a video made of the pictures.
		if m.Photos() != 2 || len(m.Streams) != 2+clips || m.Streams[0].Container != platform.Picture || m.Route != Route ||
			m.Title != "Resep nasi goreng" || m.Author != "Dapur Kita" || m.PageURL != l.URL || !strings.HasSuffix(m.Streams[0].URL, "/one~tplv.jpeg?sig=1") {
			t.Errorf("%s: %+v", live, m)
		}
		if clips == 1 && (m.Streams[2].Photo != 2 || !strings.HasSuffix(m.Streams[2].URL, "/two.mp4")) {
			t.Errorf("clip %+v", m.Streams[2])
		}
		if th, ok := m.BestThumbnail(); !ok || !strings.Contains(th.URL, "~tplv") {
			t.Errorf("thumbnail %q", th.URL)
		}
	}
}
