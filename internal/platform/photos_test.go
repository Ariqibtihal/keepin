package platform

import "testing"

func TestPhotoStreams(t *testing.T) {
	read := func(host, sig string) []Stream {
		return PhotoStreams([]Photo{
			{URL: "https://" + host + "/x/one~scaled-a.webp?sig=" + sig, Width: 1080, Height: 1440},
			{URL: "https://" + host + "/" + sig + "/two!h5_1080jpg", Clip: "https://" + host + "/clip?" + sig},
			{URL: "https://" + host + "/" + sig, Key: "three"},
		})
	}
	got := read("p3.example", "abc")
	var ids []string
	for _, s := range got {
		ids = append(ids, s.ID)
	}
	if len(got) != 4 || got[0].ID != "1" || got[1].ID != "2" || got[2].ID != "2v" || got[3].ID != "3" {
		t.Fatalf("streams %v", ids)
	}
	if got[2].Photo != 2 || got[2].Container != "mp4" || got[1].Container != Picture || got[0].Width != 1080 {
		t.Errorf("%+v", got)
	}
	if m := (&Media{Streams: got}); m.Photos() != 3 || (&Media{Streams: []Stream{{ID: "18"}}}).Photos() != 0 {
		t.Error("the pictures are not counted")
	}
	// The same pictures by another server and signature, and no address in
	// what is kept.
	for i, s := range read("p9.example", "xyz") {
		if s.Identity != got[i].Identity || len(s.Identity) > 17 {
			t.Errorf("%s: %q, then %q", s.ID, got[i].Identity, s.Identity)
		}
	}
	if got[0].Identity == got[1].Identity || got[1].Identity == got[2].Identity {
		t.Error("two pictures have one mark")
	}
}
