package rednote

import (
	"strings"
	"testing"

	"keepin.my.id/desktop/internal/apperr"
	"keepin.my.id/desktop/internal/platform"
)

// A post of pictures, the second a live photo.
const pictures = `<script>window.__INITIAL_STATE__={"global":undefined,"noteData":{"data":{"noteData":{
"noteId":"679778c5000000001801a11c","type":"normal","title":"Dua foto","desc":"x","user":{"nickName":"Penulis Contoh"},
"imageList":[
{"fileId":"1040g1","url":"http://sns-na-i6.xhscdn.com/202612290500/ab/1040g1!h5_1080jpg","width":1080,"height":1440,"livePhoto":false},
{"fileId":"1040g2","url":"http://evil.example/2.jpg","infoList":[{"imageScene":"H5_PRV","url":"http://sns-i.rednotecdn.com/small"},{"imageScene":"H5_DTL","url":"http://sns-i.rednotecdn.com/full"}],
 "width":720,"height":960,"livePhoto":true,"stream":{"h264":[{"masterUrl":"http://evil.example/2.mp4","backupUrls":["http://sns-v27.xhscdn.com/2.mp4"]}],"h265":[{"masterUrl":"http://sns-v27.xhscdn.com/2-hevc.mp4"}]}}]}}}}</script>`

func TestPostHoldsPictures(t *testing.T) {
	c, s := serve(t, text(200, pictures))
	m, err := fetch(t, c, long)
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != id || m.Title != "Dua foto" || m.Author != "Penulis Contoh" || m.Photos() != 2 || len(m.Streams) != 3 {
		t.Fatalf("%+v", m)
	}
	one, two, clip := m.Streams[0], m.Streams[1], m.Streams[2]
	if one.URL != "https://sns-na-i6.xhscdn.com/202612290500/ab/1040g1!h5_1080jpg" || one.Height != 1440 || one.Container != platform.Picture {
		t.Errorf("first picture %+v", one)
	}
	if two.URL != "https://sns-i.rednotecdn.com/full" || clip.URL != "https://sns-v27.xhscdn.com/2.mp4" || clip.Photo != 2 {
		t.Errorf("live photo %+v, %+v", two, clip)
	}
	if s.Hosts()["evil.example"] {
		t.Error("a foreign host was asked")
	}
}

// What only pictures have may be of a shape not seen yet: a video is read as
// before, and a picture without the part that is odd.
func TestOddPictureFieldsAreLeftOut(t *testing.T) {
	c, _ := serve(t, text(200, strings.Replace(body, `{"url":"https://evil.example/c.jpg"}`, `{"url":"https://evil.example/c.jpg","fileId":7,"infoList":{},"stream":[]}`, 1)))
	if m, err := fetch(t, c, long); err != nil || m.Photos() != 0 || len(m.Streams) == 0 || len(m.Thumbnails) != 1 {
		t.Errorf("video: %+v, %v", m, err)
	}
	c, _ = serve(t, text(200, strings.Replace(pictures, `"livePhoto":false`, `"stream":[],"infoList":null`, 1)))
	if m, err := fetch(t, c, long); err != nil || m.Photos() != 2 || len(m.Streams) != 3 {
		t.Errorf("pictures: %+v, %v", m, err)
	}
	// One without an address is not left out: the post would not be whole.
	for _, odd := range []string{`"imageList":[null,`, `"imageList":["x",`, `"imageList":[{"url":null},`} {
		c, _ = serve(t, text(200, strings.Replace(pictures, `"imageList":[`, odd, 1)))
		if m, err := fetch(t, c, long); !apperr.Is(err, apperr.NoFormat) {
			t.Errorf("%s: %+v, %v", odd, m, err)
		}
	}
	for _, odd := range []string{`"imageList":null,"x":[`, `"imageList":{},"x":[`, `"x":[`} {
		c, _ = serve(t, text(200, strings.Replace(pictures, `"imageList":[`, odd, 1)))
		if m, err := fetch(t, c, long); !apperr.Is(err, apperr.NoVideo) {
			t.Errorf("%s: %+v, %v", odd, m, err)
		}
	}
}
