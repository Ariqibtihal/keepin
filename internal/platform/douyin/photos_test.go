package douyin

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"keepin.my.id/desktop/internal/apperr"
	"keepin.my.id/desktop/internal/platform"
)

// The shape of a real note's share page (December 2026), cut down to what is
// read. The clip of the second picture is that of a live photo.
const note = `<script>window._ROUTER_DATA = {"loaderData":{"note_layout":null,"note_(id)/page":{"videoInfoRes":{
"item_list":[{"aweme_id":"6961737553342991651","desc":"三张照片","aweme_type":2,"author":{"nickname":"某人"},
"images":[
{"uri":"tos-cn-i-x/aaa","url_list":["https://evil.example/aaa~q75.jpeg","%s/aaa~q75.webp?x-signature=1","%s/aaa~q75.jpeg?x-signature=1"],"download_url_list":["%s/aaa~water.jpeg"],"width":592,"height":1128},
{"uri":"tos-cn-i-x/bbb","url_list":["%s/bbb~q75.webp"],"width":1080,"height":1440,"video":{"play_addr":{"uri":"v0200fg10000c2egtqtovkemgno0u7o0","url_list":["%s/playwm/"]}}},
{"uri":"tos-cn-i-x/ccc","url_list":["%s/ccc~q75.jpeg"],"width":1080,"height":1440,"video":{"play_addr":{"uri":"","url_list":["https://evil.example/c.mp4"]}}}],
"video":{"play_addr":{"uri":"https://elsewhere.example/music.mp3"},"cover":{"url_list":["%s/cover.jpeg"]},"width":720,"height":720,"duration":0}}]}}},"errors":null}</script>`

func TestNoteHoldsPictures(t *testing.T) {
	for raw, share := range map[string]string{
		"https://www.douyin.com/note/" + id:               "/share/note/",
		"https://www.iesdouyin.com/share/slides/" + id:    "/share/slides/",
		"https://www.douyin.com/discover?modal_id=" + id:  "/share/video/", // the query says no more
		"https://v.douyin.com/Ab_c-12/":                   "/share/note/",
		"https://m.douyin.com/share/note/" + id + "/?a=1": "/share/note/",
	} {
		var host string
		c := serve(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/Ab_c-12/" {
				http.Redirect(w, r, "/share/note/"+id+"/?region=CN", http.StatusFound)
				return
			}
			if r.URL.Path != share+id+"/" {
				t.Errorf("%s asked for %s", raw, r.URL.Path)
			}
			host = "https://" + r.Host
			fmt.Fprint(w, strings.ReplaceAll(note, "%s", host))
		})
		m, err := c.Fetch(context.Background(), parse(t, raw))
		if err != nil {
			t.Fatal(raw, err)
		}
		if m.ID != id || m.Title != "三张照片" || m.Author != "某人" || m.Duration != 0 || m.Photos() != 3 || len(m.Streams) != 4 {
			t.Fatalf("%s: %+v", raw, m)
		}
		one, two, clip, three := m.Streams[0], m.Streams[1], m.Streams[2], m.Streams[3]
		if one.URL != host+"/aaa~q75.jpeg?x-signature=1" || one.Width != 592 || one.Container != platform.Picture || one.Header.Get("User-Agent") == "" {
			t.Errorf("first picture %+v", one)
		}
		if two.URL != host+"/bbb~q75.webp" || three.ID != "3" {
			t.Errorf("%+v, %+v", two, three)
		}
		u, _ := url.Parse(clip.URL)
		if clip.Photo != 2 || clip.Container != "mp4" || u.Path != "/play/" || u.Query().Get("video_id") != "v0200fg10000c2egtqtovkemgno0u7o0" {
			t.Errorf("clip %+v", clip)
		}
		if th, ok := m.BestThumbnail(); !ok || !strings.HasPrefix(th.URL, host) {
			t.Errorf("thumbnail %q", th.URL)
		}
	}
}

// The clip of a live photo in a shape not seen yet leaves the picture; a
// picture without an address leaves nothing.
func TestOddPictures(t *testing.T) {
	const clip = `{"play_addr":{"uri":"v0200fg10000c2egtqtovkemgno0u7o0","url_list":["%s/playwm/"]}}`
	for _, r := range []struct {
		old, odd string
		streams  int // 0 for none
	}{
		{clip, `[]`, 3}, {clip, `"x"`, 3}, {clip, `null`, 3}, {clip, `{"play_addr":[1]}`, 3},
		{`"width":592`, `"width":"592"`, 4}, {`"width":592`, `"width":null`, 4},
		{`"images":[`, `"images":[null,`, 0}, {`"images":[`, `"images":[{"url_list":null},`, 0}, {`"images":[`, `"images":[7,`, 0},
	} {
		c := serve(t, func(w http.ResponseWriter, req *http.Request) {
			fmt.Fprint(w, strings.ReplaceAll(strings.Replace(note, r.old, r.odd, 1), "%s", "https://"+req.Host))
		})
		m, err := c.Fetch(context.Background(), parse(t, "https://www.douyin.com/note/"+id))
		if r.streams == 0 {
			if !apperr.Is(err, apperr.NoFormat) {
				t.Errorf("%s: %+v, %v", r.odd, m, err)
			}
		} else if err != nil || m.Photos() != 3 || len(m.Streams) != r.streams {
			t.Errorf("%s: %+v, %v", r.odd, m, err)
		}
	}
}
