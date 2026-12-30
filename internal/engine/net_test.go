package engine

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"keepin.my.id/desktop/internal/apperr"
	"keepin.my.id/desktop/internal/link"
	"keepin.my.id/desktop/internal/netroute"
	"keepin.my.id/desktop/internal/transfer"
)

// Every client New makes takes the engine's one way out, also after it has
// changed: a proxy that lets nothing through is asked by each of them, and
// none goes around it.
func TestEveryClientTakesTheRoute(t *testing.T) {
	var asked atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		w.WriteHeader(http.StatusProxyAuthRequired)
	}))
	defer proxy.Close()
	e := New(portableStorage{})
	p, err := netroute.ParseProxy(strings.TrimPrefix(proxy.URL, "http://"), netroute.Proxy{})
	if err != nil {
		t.Fatal(err)
	}
	e.Net.Use(netroute.Config{Mode: netroute.Manual, Proxy: p})
	through := func(what string, do func() error) {
		t.Helper()
		before := asked.Load()
		if err := do(); apperr.CodeOf(err) != apperr.ProxyFailed {
			t.Errorf("%s: %v", what, err)
		}
		if asked.Load() == before {
			t.Errorf("%s did not ask the proxy", what)
		}
	}
	through("YouTube", func() error { _, err := e.Lookup(t.Context(), "https://youtu.be/aqz-KE-bpKQ"); return err })
	if len(e.Readers) == 0 {
		t.Fatal("no readers")
	}
	get := func(hc *http.Client) error {
		res, err := hc.Get("https://media.example/x")
		if err == nil {
			res.Body.Close()
		}
		return err
	}
	through("pictures and playlists", func() error { return get(e.HTTP) })
	for p, r := range e.Readers {
		l, ok := map[link.Platform]string{
			link.TikTok: "https://www.tiktok.com/@a/video/7300000000000000000", link.Douyin: "https://www.douyin.com/video/7300000000000000000",
			link.Bilibili: "https://www.bilibili.com/video/BV1xx411c7mD", link.Pinterest: "https://www.pinterest.com/pin/1234567890/",
			link.Threads: "https://www.threads.com/@a/post/C8abcdefghi",
		}[p]
		if !ok {
			continue
		}
		parsed, err := link.ParseText(l)
		if err != nil {
			t.Fatalf("%s: %v", l, err)
		}
		through(string(p), func() error { _, err := r.Fetch(t.Context(), parsed); return err })
	}
	// Media, over any version of IP and over one pinned.
	for _, network := range []string{"", "tcp4", "tcp6"} {
		through("media "+network, func() error {
			f, err := os.Create(filepath.Join(t.TempDir(), "part"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			_, err = e.Downloader.Check(t.Context(), transfer.Source{URL: "https://media.example/v", Size: 100, DialNetwork: network})
			return err
		})
	}
}
