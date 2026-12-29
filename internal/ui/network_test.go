package ui

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"keepin.my.id/desktop/internal/apperr"
	"keepin.my.id/desktop/internal/i18n"
	"keepin.my.id/desktop/internal/jobs"
	"keepin.my.id/desktop/internal/netroute"
	"keepin.my.id/desktop/internal/settings"
)

// vault is a system's password store; full, it keeps nothing.
type vault struct {
	mu   sync.Mutex
	kept map[string]string
	full bool
}

func (v *vault) Get(key string) ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if s, ok := v.kept[key]; ok {
		return []byte(s), nil
	}
	return nil, errors.New("none")
}

func (v *vault) Set(key string, value []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.full {
		return errors.ErrUnsupported
	}
	v.kept[key] = string(value)
	return nil
}

func (v *vault) Delete(key string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.kept, key)
	return nil
}

func (v *vault) has(text string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return strings.Contains(v.kept["proxy"], text)
}

// netHarness is the app with a way out to choose, at its settings.
type netHarness struct {
	*harness
	route   *netroute.Route
	vault   *vault
	store   *settings.Store
	path    string
	changes int
}

func newNetHarness(t *testing.T, w, h float32, dark bool, st settings.Settings) *netHarness {
	t.Helper()
	if err := RegisterFonts(); err != nil {
		t.Fatal(err)
	}
	n := &netHarness{harness: &harness{t: t, looker: &fakeLooker{}, jobs: &fakeJobs{}}, route: netroute.New(), vault: &vault{kept: map[string]string{}}}
	n.route.Secrets = n.vault
	n.route.System = func(*http.Request) (*url.URL, error) { return nil, nil }
	n.path = filepath.Join(t.TempDir(), "settings.json")
	n.store = &settings.Store{Path: n.path}
	if err := n.store.Save(st); err != nil {
		t.Fatal(err)
	}
	n.route.Use(st.Network)
	d := Deps{Looker: n.looker, Jobs: n.jobs, Settings: n.store, Initial: n.store.Current(), DefaultDir: `C:\x`, Version: "0.6.0-test",
		Network: n.route, NetworkChanged: func() { n.changes++ }}
	n.tt = ui.NewTesterWith(View(d, func(a *App) { n.app = a }, nil), w, h, ui.TesterOptions{Dark: dark})
	t.Cleanup(n.tt.Close)
	n.tt.Key(ui.Cmd, ui.KeyComma)
	n.until("settings", func() bool { return n.tt.HasText(i18n.T(i18n.Lang(st.Language), "network.test")) })
	return n
}

func (n *netHarness) press(name string) {
	n.t.Helper()
	if err := n.tt.Click(name); err != nil {
		n.t.Fatal(err)
	}
	n.tt.Frame()
}

// field is what the text field of that name holds.
func (n *netHarness) field(name string) string {
	n.t.Helper()
	a, ok := n.tt.AccessByRole(ui.RoleTextField, name)
	if !ok {
		n.t.Fatalf("no field named %q", name)
	}
	return a.Value
}

// write replaces what a field holds, all at once as a paste does.
func (n *netHarness) write(field, text string) {
	n.t.Helper()
	n.press(field) // its name, which gives it the focus
	n.tt.Key(ui.Cmd, ui.KeyA)
	n.tt.Key(0, ui.KeyBackspace)
	n.tt.Type(text)
	n.tt.Frame()
}

// A manual proxy is used once it is complete and its button is pressed: a
// whole address pasted fills the fields, the password goes to the system's
// store and never to settings.json, and going back to no proxy is one press.
func TestNetworkManualProxy(t *testing.T) {
	n := newNetHarness(t, 960, 2800, false, settings.Defaults())
	if n.tt.HasText("Alamat proxy") {
		t.Fatal("the fields of a manual proxy show without it")
	}
	n.press("Manual")
	n.until("fields", func() bool { return n.tt.HasExactText("Alamat proxy") && n.tt.HasExactText("Belum dipakai") })
	if n.route.Config().Mode != netroute.System || n.changes != 0 {
		t.Fatalf("a proxy without an address is in use: %+v", n.route.Config())
	}
	n.write("Alamat proxy", "proxy.example")
	n.press("Pakai proxy ini")
	n.until("problem", func() bool { return n.tt.HasText("Tulis alamat proxy sebagai host:port.") })
	if n.route.Config().Mode != netroute.System {
		t.Fatal("half an address is in use")
	}

	n.write("Alamat proxy", "socks5://ana:s3cret%21@proxy.example:1080")
	kind, _ := n.tt.AccessByRole(ui.RolePopUpButton, "Jenis proxy")
	if kind.Value != "SOCKS5" || n.field("Alamat proxy") != "proxy.example:1080" || n.field("Nama pengguna (opsional)") != "ana" {
		t.Fatalf("filled: %q, %q, %q", kind.Value, n.field("Alamat proxy"), n.field("Nama pengguna (opsional)"))
	}
	if n.tt.HasText("s3cret") || strings.Contains(n.field("Kata sandi (opsional)"), "s3cret") {
		t.Fatal("the password can be read on the screen")
	}
	n.press("Pakai proxy ini")
	want := netroute.Config{Mode: netroute.Manual, Proxy: netroute.Proxy{Kind: netroute.SOCKS5, Host: "proxy.example", Port: 1080, User: "ana"}}
	n.until("in use", func() bool { return n.tt.HasExactText("Sedang dipakai") })
	if got := n.route.Config(); !reflect.DeepEqual(got, want) || n.changes != 1 {
		t.Fatalf("in use: %+v, told %d times", got, n.changes)
	}
	if got := n.store.Current().Network; !reflect.DeepEqual(got, want) {
		t.Fatalf("saved: %+v", got)
	}
	n.until("password kept", func() bool { return n.vault.has("s3cret!") })
	if raw, _ := os.ReadFile(n.path); strings.Contains(string(raw), "s3cret") {
		t.Fatalf("the password is in settings.json:\n%s", raw)
	}

	// The kinds without a password show no field for one.
	n.press("Tanpa proxy")
	if got := n.route.Config(); got.Mode != netroute.None || got.Proxy != want.Proxy {
		t.Fatalf("after Tanpa proxy: %+v", got)
	}
	n.press("Manual") // the one given before, at once
	if got := n.route.Config(); got.Mode != netroute.Manual || n.store.Current().Network.Mode != netroute.Manual {
		t.Fatalf("after Manual: %+v", got)
	}
}

// Where the system keeps no password, the screen says how long it lasts.
func TestNetworkWithoutPasswordStore(t *testing.T) {
	n := newNetHarness(t, 960, 2800, false, settings.Defaults())
	n.vault.full = true
	n.press("Manual")
	n.write("Alamat proxy", "http://ana:word@proxy.example:8080")
	n.press("Pakai proxy ini")
	n.until("note", func() bool { return n.tt.HasText("hanya berlaku sampai Keepin ditutup") })
}

// The version of IP and the resolvers Keepin knows apply at once; the user's
// own resolver waits for a usable address.
func TestNetworkIPAndDNS(t *testing.T) {
	n := newNetHarness(t, 960, 2800, false, settings.Defaults())
	n.press("Hanya IPv4")
	if n.route.Config().IP != netroute.IPv4 || n.store.Current().Network.IP != netroute.IPv4 {
		t.Fatalf("IP: %+v", n.route.Config())
	}
	pick := func(name string) {
		t.Helper()
		n.pickLanguage("DNS over HTTPS", name)
		n.tt.Frame()
	}
	pick("Quad9")
	if n.route.Config().DNS != netroute.Quad9 {
		t.Fatalf("DNS: %+v", n.route.Config())
	}
	n.until("limits", func() bool { return n.tt.HasText("yt-dlp tidak bisa memakai DNS over HTTPS") })
	pick("Alamat sendiri")
	if n.route.Config().DNS != netroute.Quad9 {
		t.Fatal("a resolver without an address is in use")
	}
	n.write("Alamat DNS over HTTPS", "http://dns.example/dns-query")
	n.press("Pakai DNS ini")
	n.until("problem", func() bool { return n.tt.HasText("Tulis alamat yang diawali https://") })
	n.write("Alamat DNS over HTTPS", "https://dns.example/dns-query")
	n.press("Pakai DNS ini")
	if got := n.route.Config(); got.DNS != netroute.CustomDNS || got.DNSURL != "https://dns.example/dns-query" {
		t.Fatalf("DNS: %+v", got)
	}
}

// What cannot be saved is not used, and the choice goes back.
func TestNetworkNotSaved(t *testing.T) {
	n := newNetHarness(t, 960, 2800, false, settings.Defaults())
	n.store.Replace = func(string, string) error { return errors.New("full") }
	n.press("Tanpa proxy")
	if n.route.Config().Mode != netroute.System || n.changes != 0 {
		t.Fatalf("in use: %+v", n.route.Config())
	}
	n.until("back", func() bool { return n.tt.Checked("Sistem") && n.tt.HasText(i18n.T(i18n.ID, "settings.savefailed")) })
}

// The test asks by the fields as they are, used or not, and says plainly what
// is wrong.
func TestNetworkTest(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusProxyAuthRequired)
	}))
	defer proxy.Close()
	n := newNetHarness(t, 960, 2800, false, settings.Defaults())
	n.press("Manual")
	n.write("Alamat proxy", strings.TrimPrefix(proxy.URL, "http://"))
	n.press("Uji koneksi")
	n.until("answer", func() bool { return n.tt.HasText("Nama pengguna atau kata sandi proxy salah.") })
	if n.route.Config().Mode != netroute.System {
		t.Fatal("a test changed the way out")
	}
	n.write("Alamat proxy", "127.0.0.1:1") // another proxy: that answer is not of it
	if n.tt.HasText("kata sandi proxy salah") {
		t.Fatal("the answer of another proxy still shows")
	}
}

// Every reason a test can give has a sentence of its own.
func TestNetworkReasons(t *testing.T) {
	seen := map[string]netroute.Reason{}
	for _, r := range []netroute.Reason{netroute.Refused, netroute.Timeout, netroute.NoName, netroute.Password, netroute.Denied, netroute.Unreachable, netroute.Speech, netroute.Address} {
		text := reportText(i18n.EN, netroute.Report{Proxy: true, AtProxy: true, Reason: r})
		if was, ok := seen[text]; ok || strings.HasPrefix(text, "network.") {
			t.Errorf("%s reads %q, as %s", r, text, was)
		}
		seen[text] = r
	}
	for _, r := range []netroute.Reason{netroute.Refused, netroute.Timeout, netroute.NoName, netroute.Unreachable, netroute.Resolver} {
		if text := reportText(i18n.EN, netroute.Report{Reason: r}); seen[text] != "" || strings.HasPrefix(text, "network.") {
			t.Errorf("%s reads %q", r, text)
		}
	}
	if text := reportText(i18n.EN, netroute.Report{Reason: netroute.Denied}); text != i18n.T(i18n.EN, "network.fail.unreachable") {
		t.Errorf("a reason without a sentence reads %q", text)
	}
	if text := reportText(i18n.EN, netroute.Report{Proxy: true, Took: 412e6}); text != "Through the proxy in 412 ms" {
		t.Errorf("a success reads %q", text)
	}
}

// A job that waits because of the user's own proxy says so.
func TestNetworkStateText(t *testing.T) {
	j := jobs.Job{State: jobs.WaitingNetwork, Err: apperr.ProxyFailed}
	if got := stateText(i18n.EN, j); got != i18n.Error(i18n.EN, apperr.ProxyFailed) {
		t.Errorf("%q", got)
	}
	j.Err = apperr.Offline
	if got := stateText(i18n.EN, j); got != i18n.T(i18n.EN, "state.network") {
		t.Errorf("%q", got)
	}
}

// Typed one character at a time, an address is left as it is written.
func TestNetworkTyping(t *testing.T) {
	f := NewNetworkForm(NetworkHost{Route: netroute.New(), Lang: func() i18n.Lang { return i18n.EN }})
	const whole = "http://ana:word@proxy.example:8080"
	for i := range whole {
		f.Address.Set(whole[:i+1])
		f.Typed()
	}
	if f.Address.Peek() != whole || f.User.Peek() != "" {
		t.Fatalf("typed: %q, user %q", f.Address.Peek(), f.User.Peek())
	}
	f.Kind.Set(netroute.SOCKS5)
	f.Address.Set("")
	f.Typed()
	f.Address.Set(whole)
	f.Typed()
	if f.Address.Peek() != "proxy.example:8080" || f.User.Peek() != "ana" || f.Password.Peek() != "word" || f.Kind.Peek() != netroute.HTTP {
		t.Fatalf("pasted: %q, %q, %q", f.Address.Peek(), f.User.Peek(), f.Kind.Peek())
	}
}

// Pictures of the group; KEEPIN_SHOTS names the folder.
func TestNetworkShots(t *testing.T) {
	if os.Getenv("KEEPIN_SHOTS") == "" {
		t.Skip("set KEEPIN_SHOTS to a folder")
	}
	for _, l := range i18n.Languages() {
		for _, narrow := range []bool{false, true} {
			st := settings.Defaults()
			st.Language = string(l.Lang)
			st.Network = netroute.Config{Mode: netroute.Manual, Proxy: netroute.Proxy{Kind: netroute.SOCKS5, Host: "proxy.example", Port: 1080, User: "ana"}, DNS: netroute.CustomDNS}
			w, name := float32(960), "jaringan-"+st.Language
			if narrow {
				w, name = 560, name+"-sempit"
			}
			newNetHarness(t, w, 2300, narrow, st).shot(name)
		}
	}
}

// A file that could not be read at start is read with the first change saved:
// its way out is then in use, and the group already open shows it.
func TestNetworkReadLate(t *testing.T) {
	kept := settings.Defaults()
	kept.Network = netroute.Config{Mode: netroute.Manual, Proxy: netroute.Proxy{Kind: netroute.SOCKS5, Host: "proxy.example", Port: 1080}, IP: netroute.IPv4}
	n := newNetHarness(t, 960, 2800, false, settings.Defaults())
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := (&settings.Store{Path: path}).Save(kept); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.Rename(path, path+".held"), os.Mkdir(path, 0o755)); err != nil {
		t.Fatal(err)
	}
	st := &settings.Store{Path: path}
	st.Load()
	d := Deps{Looker: n.looker, Jobs: n.jobs, Settings: st, Initial: st.Current(), DefaultDir: `C:\x`, Version: "0.6.0-test", Network: n.route}
	tt := ui.NewTesterWith(View(d, func(*App) {}, nil), 960, 2200, ui.TesterOptions{})
	defer tt.Close()
	n.tt.Close()
	n.tt = tt
	tt.Key(ui.Cmd, ui.KeyComma)
	n.until("settings", func() bool { return tt.HasText("Uji koneksi") })
	if err := errors.Join(os.Remove(path), os.Rename(path+".held", path)); err != nil {
		t.Fatal(err)
	}
	n.press("Gelap") // any other setting
	if got := n.route.Config(); !reflect.DeepEqual(got, kept.Network) {
		t.Fatalf("in use: %+v", got)
	}
	n.until("the proxy", func() bool { return tt.HasExactText("Sedang dipakai") && tt.Checked("Hanya IPv4") })
	if n.field("Alamat proxy") != "proxy.example:1080" {
		t.Errorf("the address shown is %q", n.field("Alamat proxy"))
	}
}

// Who resolves the names is told as it is: a SOCKS4 proxy does not.
func TestNetworkLimitsOfSOCKS4(t *testing.T) {
	f := NewNetworkForm(NetworkHost{Route: netroute.New(), Lang: func() i18n.Lang { return i18n.EN }})
	f.Mode.Set(netroute.Manual)
	f.DNS.Set(netroute.Quad9)
	for _, k := range netroute.Kinds() {
		f.Kind.Set(k)
		if got := strings.Contains(f.Limits(), i18n.T(i18n.EN, "network.limit.proxydns")); got == (k == netroute.SOCKS4) {
			t.Errorf("%s: %q", k, f.Limits())
		}
	}
}
