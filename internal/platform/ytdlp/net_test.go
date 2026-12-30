package ytdlp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"keepin.my.id/desktop/internal/apperr"
	"keepin.my.id/desktop/internal/components"
	"keepin.my.id/desktop/internal/netroute"
	"keepin.my.id/desktop/internal/tool"
)

// yt-dlp goes out as Keepin does: through its proxy, whose password no
// argument shows, past it for the site on the list alone, and never by the
// system's proxy when the route says none.
func TestGoesTheSameWay(t *testing.T) {
	proxy := netroute.Proxy{Kind: netroute.SOCKS5, Host: "p.example", Port: 1080, User: "ann", Password: "s3cret/@"}
	const written = "socks5h://ann:s3cret%2F%40@p.example:1080"
	page := "https://www.tiktok.com/@scout2015/video/6718335390845095173"
	yt := "https://www.youtube.com/watch?v=dQw4w9WgXcQ"
	for _, c := range []struct {
		name, page string
		cfg        netroute.Config
		proxied    bool
		except     string   // the hosts reached without it
		runs       []string // the version of IP of each run
	}{
		{"none", page, netroute.Config{Mode: netroute.None}, false, "", []string{""}},
		{"manual", page, netroute.Config{Mode: netroute.Manual, Proxy: proxy}, true, "", []string{""}},
		{"on the list", page, netroute.Config{Mode: netroute.Manual, Proxy: proxy, Bypass: []string{"*.tiktok.com"}}, true, ".tiktok.com,www.tiktok.com", []string{""}},
		{"all on the list", page, netroute.Config{Mode: netroute.Manual, Proxy: proxy, Bypass: []string{"*"}}, false, "", []string{""}},
		{"IPv4", yt, netroute.Config{Mode: netroute.None, IP: netroute.IPv4}, false, "", []string{"-4"}},
		{"IPv6, but through a proxy", yt, netroute.Config{Mode: netroute.Manual, Proxy: proxy, IP: netroute.IPv6}, true, "", []string{""}},
		{"any", yt, netroute.Config{Mode: netroute.None}, false, "", []string{"", "-4", "-6"}},
	} {
		var calls []tool.Command
		cl := client(&fakeRunner{}, nil, components.YtDlp)
		cl.Runner = &seqRunner{fn: func(cmd tool.Command) error {
			calls = append(calls, cmd)
			fmt.Fprint(cmd.Stderr, "ERROR: [x] Unable to download webpage: timed out\n")
			return &tool.ExitError{Code: 1}
		}}
		cl.RetryIPFamilies = true
		cl.Net = netroute.New()
		cl.Net.Use(c.cfg)
		_, _ = cl.Fetch(context.Background(), parse(t, c.page))
		if len(calls) != len(c.runs) {
			t.Errorf("%s: %d runs, want %d", c.name, len(calls), len(c.runs))
			continue
		}
		_ = cl.Download(context.Background(), c.page, "f", t.TempDir()+"/x", nil)
		for i, cmd := range calls {
			if strings.Contains(strings.Join(cmd.Args, " "), "s3cret") {
				t.Errorf("%s: the arguments show the password: %q", c.name, cmd.Args)
			}
			at := slices.Index(cmd.Args, "--proxy")
			if direct := at >= 0 && cmd.Args[at+1] == ""; direct == c.proxied {
				t.Errorf("%s: arguments %q", c.name, cmd.Args)
			}
			for _, v := range []string{"http_proxy=", "https_proxy=", "all_proxy="} {
				if slices.Contains(cmd.Env, v+written) != c.proxied {
					t.Errorf("%s: environment %q", c.name, cmd.Env)
				}
			}
			if c.proxied && !slices.Contains(cmd.Env, "no_proxy="+c.except) {
				t.Errorf("%s: environment %q", c.name, cmd.Env)
			}
			if i < len(c.runs) && c.runs[i] == "" && (slices.Contains(cmd.Args, "-4") || slices.Contains(cmd.Args, "-6")) ||
				i < len(c.runs) && c.runs[i] != "" && !slices.Contains(cmd.Args, c.runs[i]) {
				t.Errorf("%s: run %d with %q, want %q", c.name, i, cmd.Args, c.runs[i])
			}
		}
	}
	cl := client(&fakeRunner{}, nil, components.YtDlp)
	cl.Net = netroute.New()
	cl.Net.Use(netroute.Config{Mode: netroute.Manual})
	if _, err := cl.Fetch(context.Background(), parse(t, page)); apperr.CodeOf(err) != apperr.ProxyFailed {
		t.Errorf("a proxy without an address: %v", err)
	}
	cl.Net = nil
	if way, err := cl.wayOut(page); err != nil || way.args != nil || way.env != nil {
		t.Errorf("without a route: %+v, %v", way, err)
	}
}

func TestProxyTrouble(t *testing.T) {
	for line, want := range map[string]apperr.Code{
		"ERROR: [Instagram] C1: Unable to download webpage: Tunnel connection failed: 407 Proxy Authentication Required (caused by ProxyError)": apperr.ProxyFailed,
		`ERROR: [Instagram] C1: Unsupported proxy type: "https"`:                                                                                apperr.ProxyFailed,
		"ERROR: [twitter] 1: Unable to download webpage: ('Unable to connect to proxy', timeout())":                                             apperr.ProxyFailed,
		"ERROR: [twitter] 1: Unable to download webpage: HTTP Error 404: Not Found":                                                             apperr.Unavailable,
	} {
		if err := classify([]byte(line), true); apperr.CodeOf(err) != want {
			t.Errorf("%s: %v, want %s", line, err, want)
		}
	}
	if err := classify([]byte("ERROR: [x] 1: This proxy video is private"), false); apperr.CodeOf(err) != apperr.Restricted {
		t.Errorf("without a proxy: %v", err)
	}
}

// A media server that is not reached because the proxy fails is told so.
func TestProbesTellOfTheProxy(t *testing.T) {
	lost := &url.Error{Op: "Get", URL: "https://x", Err: apperr.New(apperr.ProxyFailed, "refused")}
	if redirectRefused(lost) != "" {
		t.Error("a proxy that fails is taken for a redirect refused")
	}
	if err := (probeReport{offline: 1, lost: lost}).passing(context.Background(), "x"); apperr.CodeOf(err) != apperr.ProxyFailed || strings.Contains(err.Error(), "https://") {
		t.Errorf("%v", err)
	}
	if err := (probeReport{offline: 1, lost: errors.New("reset")}).passing(context.Background(), "x"); apperr.CodeOf(err) != apperr.Offline {
		t.Errorf("%v", err)
	}
}

// The client pinned to a version of IP keeps to the route.
func TestPinnedClientKeepsTheRoute(t *testing.T) {
	r := netroute.New()
	cl := &Client{HTTP: &http.Client{Transport: r.Transport(nil)}}
	r.Use(netroute.Config{Mode: netroute.Manual})
	hc := cl.httpClient("tcp4")
	if hc == cl.HTTP || cl.httpClient("tcp4") != hc {
		t.Error("not one client of its own")
	}
	if _, err := hc.Get("https://example.invalid/"); apperr.CodeOf(err) != apperr.ProxyFailed {
		t.Errorf("%v", err)
	}
}
