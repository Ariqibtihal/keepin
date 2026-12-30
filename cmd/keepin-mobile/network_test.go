package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"keepin.my.id/desktop/cmd/keepin-mobile/phone"
	"keepin.my.id/desktop/internal/apperr"
	"keepin.my.id/desktop/internal/i18n"
	"keepin.my.id/desktop/internal/jobs"
	"keepin.my.id/desktop/internal/netroute"
	"keepin.my.id/desktop/internal/settings"
	kui "keepin.my.id/desktop/internal/ui"
	"keepin.my.id/desktop/internal/update"
)

// routeEngine is a fake engine with a way out.
type routeEngine struct {
	fakeEngine
	route   *netroute.Route
	changes atomic.Int32
}

func (e *routeEngine) Route() *netroute.Route { return e.route }
func (e *routeEngine) NetworkChanged()        { e.changes.Add(1) }

func fieldText(t *testing.T, tt *ui.Tester, name string) string {
	t.Helper()
	f, ok := tt.AccessByRole(ui.RoleTextField, name)
	if !ok {
		t.Fatalf("no field %q; shown: %q", name, tt.Texts())
	}
	return f.Value
}

func TestNetworkSettings(t *testing.T) {
	root, p := t.TempDir(), &fakePhone{}
	e := &routeEngine{route: netroute.New()}
	a := newApp(root, e, p)
	a.version = "0.6.0"
	a.updates = newUpdates(&fakeUpdater{st: update.State{}})
	tt := ui.NewTester(a.view, 360, 4200)
	end := func(a *app) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		a.close(ctx)
		a.pictures.reads.Wait() // they write into the test's folder
	}
	t.Cleanup(func() { end(a); tt.Close() })
	a.page.Set(pageSettings)
	tt.Frame()

	click(t, tt, "Manual")
	if !tt.HasText("Alamat proxy") || !tt.HasText("Belum dipakai") || e.route.Config().Mode != netroute.System {
		t.Fatalf("Manual without an address: %+v; shown: %q", e.route.Config(), tt.Texts())
	}
	click(t, tt, "Alamat proxy") // its name, which gives it the focus
	tt.Type("https://ana:s3cret@proxy.example:8443")
	tt.Frame()
	if got := fieldText(t, tt, "Alamat proxy"); got != "proxy.example:8443" {
		t.Errorf("the address reads %q", got)
	}
	if fieldText(t, tt, "Nama pengguna (opsional)") != "ana" || strings.Contains(fieldText(t, tt, "Kata sandi (opsional)"), "s3cret") {
		t.Error("the account does not fill its fields, or can be read")
	}
	if !tt.HasText("Instagram dan X tidak bisa lewat proxy jenis HTTPS") || !tt.HasText("Pemutar video dan halaman verifikasi YouTube tetap memakai koneksi Android.") {
		t.Errorf("what cannot follow is not said: %q", tt.Texts())
	}
	click(t, tt, "Jenis proxy")
	until(t, tt, "the kinds", func() bool { return tt.HasExactText("SOCKS5") })
	click(t, tt, "SOCKS5")
	until(t, tt, "the kind", func() bool { return !a.sheet.open.Peek() && !tt.HasText("proxy jenis HTTPS") })
	tt.Advance(time.Second) // the sheet is gone
	click(t, tt, "Pakai proxy ini")
	want := netroute.Config{Mode: netroute.Manual, Proxy: netroute.Proxy{Kind: netroute.SOCKS5, Host: "proxy.example", Port: 8443, User: "ana"}}
	if got := e.route.Config(); !reflect.DeepEqual(got, want) || !reflect.DeepEqual(a.prefs.Peek().Network, want) || e.changes.Load() != 1 {
		t.Fatalf("in use %+v, saved %+v, told %d times", got, a.prefs.Peek().Network, e.changes.Load())
	}
	until(t, tt, "how long the password lasts", func() bool { return tt.HasText("hanya berlaku sampai Keepin ditutup") })
	if raw, _ := os.ReadFile(filepath.Join(root, "settings.json")); strings.Contains(string(raw), "s3cret") {
		t.Errorf("the password is in settings.json:\n%s", raw)
	}
	// Android's own look for an update cannot go through it.
	until(t, tt, "the background check ended", func() bool { return p.followed().Title != "" && !p.followed().On })
	click(t, tt, "Tanpa proxy")
	until(t, tt, "the background check back", func() bool { f := p.followed(); return f.On && f.Direct })

	click(t, tt, "DNS over HTTPS")
	until(t, tt, "the resolvers", func() bool { return tt.HasExactText("AdGuard") })
	tt.Advance(time.Second)
	click(t, tt, "AdGuard")
	tt.Advance(time.Second)
	if e.route.Config().DNS != netroute.AdGuard {
		t.Errorf("DNS: %+v", e.route.Config())
	}

	// The next start goes the same way.
	click(t, tt, "Hanya IPv6")
	next := &routeEngine{route: netroute.New()}
	b := newApp(root, next, &fakePhone{})
	t.Cleanup(func() { end(b) })
	if got := next.route.Config(); got.Mode != netroute.None || got.IP != netroute.IPv6 || got.Proxy != want.Proxy {
		t.Errorf("after a new start: %+v", got)
	}
}

// How the test of the connection went is in sight where its button is the last
// thing above the navigation, which floats over the page in glass.
func TestResultOfTheTestIsInSight(t *testing.T) {
	for _, glass := range []bool{false, true} {
		e := &routeEngine{route: netroute.New()}
		root := t.TempDir()
		(&settings.Store{Path: filepath.Join(root, "settings.json")}).Save(settings.Settings{SchemaVersion: 1, Language: "id", Glass: glass,
			Network: netroute.Config{Mode: netroute.Manual, Proxy: netroute.Proxy{Kind: netroute.HTTP, Host: "127.0.0.1", Port: 1}}})
		a := newApp(root, e, &fakePhone{})
		tt := ui.NewTester(a.view, 390, 800)
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			a.close(ctx)
			tt.Close()
			a.pictures.reads.Wait()
		})
		tt.SetInsets(30, 0, 48, 0) // Android's bars, which a page goes on behind
		shows(tt, pageSettings, a)
		bar, ok := tt.Find("Navigasi utama")
		if !ok {
			t.Fatal("no navigation")
		}
		var button ui.Rect
		for range 600 {
			if button, ok = tt.Find("Uji koneksi"); ok && button.Y+button.H < bar.Y {
				break
			}
			tt.Scroll(middle, 0, 10)
			tt.Advance(50 * time.Millisecond)
		}
		if !ok || button.Y+button.H >= bar.Y {
			t.Fatalf("glass %v: the button is at %+v", glass, button)
		}
		click(t, tt, "Uji koneksi")
		says := func() string { text, _ := a.network.Result(); return text }
		until(t, tt, "a result", func() bool { return ui.Untrack(says) != "" })
		tt.Advance(time.Second)
		line, ok := tt.Find(ui.Untrack(says))
		if bar, _ = tt.Find("Navigasi utama"); !ok || line.Y+line.H > bar.Y {
			t.Errorf("glass %v: the result is at %+v (%v), the navigation at %+v", glass, line, ok, bar)
		}
	}
}

// The phone's proxy is asked for once for a network, and a phone that does
// not answer is asked again.
func TestPhoneProxy(t *testing.T) {
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY"} {
		if os.Getenv(name) != "" || os.Getenv(strings.ToLower(name)) != "" {
			t.Skip(name + " is set")
		}
	}
	asked, have, fail := 0, phone.Proxy{Host: "10.0.0.2", Port: 3128, Bypass: "*.local.example,intranet"}, errors.New("busy")
	e := newEngineFor(&fakePhone{proxy: func() (phone.Proxy, error) { asked++; return have, fail }})
	of := func(address string) string {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, address, nil)
		u, err := e.Net.System(req)
		if err != nil {
			t.Fatal(err)
		}
		if u == nil {
			return ""
		}
		return u.String()
	}
	if got := of("https://example.com/"); got != "" || asked != 1 {
		t.Fatalf("a phone that does not answer gives %q", got)
	}
	fail = nil
	if got := of("https://example.com/"); got != "http://10.0.0.2:3128" || asked != 2 {
		t.Fatalf("%q after %d questions", got, asked)
	}
	if of("https://a.local.example/") != "" || of("https://intranet/") != "" || asked != 2 {
		t.Errorf("the hosts left out go through it, or the phone was asked again (%d)", asked)
	}
	have = phone.Proxy{}
	e.ProxyMayDiffer()
	if got := of("https://example.com/"); got != "" || asked != 3 {
		t.Errorf("another network: %q after %d questions", got, asked)
	}
	newEngine().ProxyMayDiffer() // without a phone
}

// Every client of the phone's engine takes the one way out.
func TestEngineFollowsRoute(t *testing.T) {
	var asked atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		w.WriteHeader(http.StatusProxyAuthRequired)
	}))
	defer proxy.Close()
	e := newEngineFor(&fakePhone{})
	p, err := netroute.ParseProxy(strings.TrimPrefix(proxy.URL, "http://"), netroute.Proxy{})
	if err != nil {
		t.Fatal(err)
	}
	e.Net.Use(netroute.Config{Mode: netroute.Manual, Proxy: p})
	for _, link := range []string{"https://www.youtube.com/watch?v=aqz-KE-bpKQ", "https://www.tiktok.com/@a/video/7300000000000000000", "https://www.facebook.com/watch/?v=1234567890"} {
		before := asked.Load()
		if _, err := e.Lookup(t.Context(), link); apperr.CodeOf(err) != apperr.ProxyFailed {
			t.Errorf("%s: %v", link, err)
		}
		if asked.Load() == before {
			t.Errorf("%s was not asked for through the proxy", link)
		}
	}
}

func TestNetworkStatus(t *testing.T) {
	setLang("id")
	if got, want := jobText(jobs.Job{State: jobs.WaitingNetwork, Err: apperr.NameFailed}), i18n.Error(i18n.ID, apperr.NameFailed); got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

// TestNetworkShots draws the group into KEEPIN_SHOTS.
func TestNetworkShots(t *testing.T) {
	if os.Getenv("KEEPIN_SHOTS") == "" {
		t.Skip("set KEEPIN_SHOTS to a folder")
	}
	kui.RegisterFonts()
	for _, l := range i18n.Languages() {
		// Not t.TempDir, whose removal fails on Windows while a picture is read.
		root, _ := os.MkdirTemp("", "keepin-shots")
		defer os.RemoveAll(root)
		st := &settings.Store{Path: filepath.Join(root, "settings.json")}
		st.Update(func(s *settings.Settings) {
			s.Language = string(l.Lang)
			s.Network = netroute.Config{Mode: netroute.Manual, DNS: netroute.CustomDNS,
				Proxy: netroute.Proxy{Kind: netroute.HTTPS, Host: "proxy.example", Port: 8443, User: "ana"}}
		})
		a := newApp(root, &routeEngine{route: netroute.New()}, &fakePhone{})
		tt := ui.NewTester(a.view, 360, 4400)
		a.page.Set(pageSettings)
		tt.Frame()
		tt.Frame()
		shoot1(t, tt, "jaringan-hp-"+string(l.Lang))
		tt.Close()
	}
	setLang("id")
}

// Settings that could not be read at start are read with the first change
// saved: their way out is then in use, and the page shows it.
func TestNetworkReadLate(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "settings.json")
	want := netroute.Config{Mode: netroute.Manual, Proxy: netroute.Proxy{Kind: netroute.SOCKS5, Host: "proxy.example", Port: 1080}}
	if _, err := (&settings.Store{Path: path}).Update(func(s *settings.Settings) { s.Network = want }); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.Rename(path, path+".held"), os.Mkdir(path, 0o755)); err != nil {
		t.Fatal(err)
	}
	e := &routeEngine{route: netroute.New()}
	a, tt := startEngine(t, root, e, &fakePhone{})
	a.page.Set(pageSettings)
	tt.Frame()
	if err := errors.Join(os.Remove(path), os.Rename(path+".held", path)); err != nil {
		t.Fatal(err)
	}
	a.set(func(s *settings.Settings) { s.MaxActive = 2 })
	if got := e.route.Config(); !reflect.DeepEqual(got, want) || e.changes.Load() != 1 {
		t.Fatalf("in use %+v, told %d times", got, e.changes.Load())
	}
	until(t, tt, "the proxy in use", func() bool { return tt.HasText("Sedang dipakai") })
	if got := fieldText(t, tt, "Alamat proxy"); got != "proxy.example:1080" {
		t.Errorf("the address reads %q", got)
	}
}

// Android names a proxy of its own for a setup script, without a port until
// the script has run: nothing goes around it meanwhile, and it is asked again.
func TestPhoneProxyNotReady(t *testing.T) {
	have := phone.Proxy{Host: "localhost", Port: -1}
	p := &phoneProxy{phone: &fakePhone{proxy: func() (phone.Proxy, error) { return have, nil }}}
	req, _ := http.NewRequest(http.MethodGet, "https://example.com/", nil)
	if u, err := p.of(req); err == nil {
		t.Errorf("without a port: %v", u)
	}
	have.Port = 40321
	if u, err := p.of(req); err != nil || u == nil || u.Host != "localhost:40321" {
		t.Errorf("%v, %v", u, err)
	}
}
