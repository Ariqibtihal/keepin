package netroute

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"keepin.my.id/desktop/internal/apperr"
)

// site is "https://example.com", on this device; httptest's certificate is
// good for that name.
func site(t *testing.T) *httptest.Server {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, r.Host, " ", r.Proto) }))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func trusting(srv *httptest.Server) *http.Transport {
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	return &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}, TLSHandshakeTimeout: 5 * time.Second}
}

func get(tr http.RoundTripper, address string) (string, error) {
	res, err := (&http.Client{Transport: tr, Timeout: 10 * time.Second}).Get(address)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	return string(b), err
}

// fakeProxy speaks every kind and leads each tunnel to the site.
type fakeProxy struct {
	t              *testing.T
	addr           string
	to             string // where every tunnel ends
	user, password string
	fail           byte // the SOCKS reply, or 1 for a 502 of HTTP
	mute           bool

	mu    sync.Mutex
	asked []string
}

func startProxy(t *testing.T, to string, secure *tls.Config) *fakeProxy {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if secure != nil {
		ln = tls.NewListener(ln, secure)
	}
	t.Cleanup(func() { ln.Close() })
	p := &fakeProxy{t: t, addr: ln.Addr().String(), to: to}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go p.serve(conn)
		}
	}()
	return p
}

func (p *fakeProxy) proxy(kind string) Proxy {
	host, port, _ := net.SplitHostPort(p.addr)
	n, _ := strconv.Atoi(port)
	return Proxy{Kind: kind, Host: host, Port: n, User: p.user, Password: p.password}
}

func (p *fakeProxy) saw(what string) {
	p.mu.Lock()
	p.asked = append(p.asked, what)
	p.mu.Unlock()
}

func (p *fakeProxy) seen() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.asked)
}

func (p *fakeProxy) serve(conn net.Conn) {
	defer conn.Close()
	in := bufio.NewReader(conn)
	if p.mute {
		io.Copy(io.Discard, in)
		return
	}
	first, err := in.Peek(1)
	if err != nil {
		return
	}
	ok := false
	switch first[0] {
	case 5:
		ok = p.socks5(conn, in)
	case 4:
		ok = p.socks4(conn, in)
	default:
		ok = p.http(conn, in)
	}
	if !ok {
		return
	}
	out, err := net.Dial("tcp", p.to)
	if err != nil {
		return
	}
	defer out.Close()
	go func() { io.Copy(out, in); out.Close() }()
	io.Copy(conn, out)
}

func (p *fakeProxy) http(conn net.Conn, in *bufio.Reader) bool {
	req, err := http.ReadRequest(in)
	if err != nil {
		return false
	}
	p.saw(req.Method + " " + req.RequestURI)
	if len(req.UserAgent()) > 0 && req.Method == http.MethodConnect {
		p.saw("agent")
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte(p.user+":"+p.password))
	switch {
	case p.user != "" && req.Header.Get("Proxy-Authorization") != want:
		fmt.Fprint(conn, "HTTP/1.1 407 Proxy Authentication Required\r\nProxy-Authenticate: Basic\r\nContent-Length: 0\r\n\r\n")
	case p.fail != 0:
		fmt.Fprint(conn, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n")
	case req.Method != http.MethodConnect:
		fmt.Fprint(conn, "HTTP/1.1 200 OK\r\nContent-Length: 5\r\n\r\nplain")
	default:
		fmt.Fprint(conn, "HTTP/1.1 200 Connection established\r\n\r\n")
		return true
	}
	return false
}

func (p *fakeProxy) socks5(conn net.Conn, in *bufio.Reader) bool {
	read := func(n int) []byte { b := make([]byte, n); io.ReadFull(in, b); return b }
	methods := read(int(read(2)[1]))
	if p.user != "" {
		if !bytes.Contains(methods, []byte{2}) {
			conn.Write([]byte{5, 0xff})
			return false
		}
		conn.Write([]byte{5, 2})
		user := string(read(int(read(2)[1])))
		password := string(read(int(read(1)[0])))
		if user != p.user || password != p.password {
			conn.Write([]byte{1, 1})
			return false
		}
		conn.Write([]byte{1, 0})
	} else {
		conn.Write([]byte{5, 0})
	}
	var host string
	switch read(4)[3] {
	case 1:
		host = netip.AddrFrom4([4]byte(read(4))).String()
	case 3:
		host = string(read(int(read(1)[0])))
	case 4:
		host = netip.AddrFrom16([16]byte(read(16))).String()
	}
	p.saw(net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(read(2))))))
	// Named by a name itself, which has to be read past.
	conn.Write(append([]byte{5, p.fail, 0, 3, 4}, "here\x00\x00"...))
	return p.fail == 0
}

func (p *fakeProxy) socks4(conn net.Conn, in *bufio.Reader) bool {
	b := make([]byte, 8)
	io.ReadFull(in, b)
	user, _ := in.ReadString(0)
	host := netip.AddrFrom4([4]byte(b[4:])).String()
	if strings.HasPrefix(host, "0.0.0.") {
		host, _ = in.ReadString(0)
		host = strings.TrimSuffix(host, "\x00")
	}
	p.saw(net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(b[2:])))))
	code := byte(90)
	if strings.TrimSuffix(user, "\x00") != p.user {
		code = 93
	} else if p.fail != 0 {
		code = 91
	}
	conn.Write([]byte{0, code, 0, 0, 0, 0, 0, 0})
	return code == 90
}

func using(cfg Config) *Route { r := New(); r.Use(cfg); return r }

// Every kind of proxy carries the request, is told the site's name rather than
// an address, and gets the password.
func TestThroughEachKind(t *testing.T) {
	srv := site(t)
	cert := &tls.Config{Certificates: srv.TLS.Certificates}
	proxyRoots = trusting(srv).TLSClientConfig.RootCAs
	defer func() { proxyRoots = nil }()
	for _, kind := range Kinds() {
		for _, user := range []string{"", "ann"} {
			t.Run(kind+user, func(t *testing.T) {
				secure := (*tls.Config)(nil)
				if kind == HTTPS {
					secure = cert
				}
				p := startProxy(t, srv.Listener.Addr().String(), secure)
				p.user = user
				if user != "" && !strings.HasPrefix(kind, "socks4") {
					p.password = "p:ss wörd"
				}
				to := "example.com"
				if kind == SOCKS4 {
					to = "192.0.2.7" // takes no names, and finding one would ask the DNS
				}
				base := trusting(srv)
				if kind == SOCKS4 {
					base.TLSClientConfig.ServerName = "example.com"
				}
				tr := using(Config{Mode: Manual, Proxy: p.proxy(kind)}).Transport(base)
				if got, err := get(tr, "https://"+to+"/x"); err != nil || got != to+" HTTP/2.0" {
					t.Fatalf("%q, %v", got, err)
				}
				want := to + ":443"
				if kind == HTTP || kind == HTTPS {
					want = "CONNECT " + want
				}
				if got := p.seen(); !slices.Equal(got, []string{want}) {
					t.Errorf("the proxy was asked %q, want %q", got, want)
				}
			})
		}
	}
}

// A request in the clear goes to an HTTP proxy whole, whose refusal is told
// as one.
func TestPlainRequest(t *testing.T) {
	p := startProxy(t, "", nil)
	p.user, p.password = "u", "p"
	r := using(Config{Mode: Manual, Proxy: p.proxy(HTTP)})
	if got, err := get(r.Transport(nil), "http://pictures.example/a.jpg"); err != nil || got != "plain" {
		t.Errorf("%q, %v", got, err)
	}
	wrong := p.proxy(HTTP)
	wrong.Password = "q"
	r.Use(Config{Mode: Manual, Proxy: wrong})
	if _, err := get(r.Transport(nil), "http://pictures.example/a.jpg"); reasonOf(err) != Password || apperr.CodeOf(err) != apperr.ProxyFailed {
		t.Errorf("%v", err)
	}
}

func TestReasons(t *testing.T) {
	old := proxyWait.Load()
	proxyWait.Store(int64(300 * time.Millisecond))
	defer func() { proxyWait.Store(old) }()
	srv := site(t)
	to := srv.Listener.Addr().String()
	closed, _ := net.Listen("tcp", "127.0.0.1:0")
	none := closed.Addr().(*net.TCPAddr).Port
	closed.Close()
	for _, c := range []struct {
		name string
		set  func(p *fakeProxy) Proxy
		want Reason
		code apperr.Code
	}{
		{"nothing listens", func(*fakeProxy) Proxy { return Proxy{HTTP, "127.0.0.1", none, "", ""} }, Refused, apperr.ProxyFailed},
		{"mute", func(p *fakeProxy) Proxy { p.mute = true; return p.proxy(SOCKS5) }, Timeout, apperr.ProxyFailed},
		{"no address", func(*fakeProxy) Proxy { return Proxy{Kind: HTTP} }, Address, apperr.ProxyFailed},
		{"wrong kind", func(p *fakeProxy) Proxy {
			q := p.proxy(HTTP)
			q.Port = srv.Listener.Addr().(*net.TCPAddr).Port
			return q
		}, Speech, apperr.ProxyFailed},
		{"HTTP password", func(p *fakeProxy) Proxy {
			p.user, p.password = "u", "p"
			q := p.proxy(HTTP)
			q.Password = "x"
			return q
		}, Password, apperr.ProxyFailed},
		{"SOCKS5 password", func(p *fakeProxy) Proxy {
			p.user, p.password = "u", "p"
			q := p.proxy(SOCKS5)
			q.Password = "x"
			return q
		}, Password, apperr.ProxyFailed},
		{"SOCKS5 without", func(p *fakeProxy) Proxy {
			p.user, p.password = "u", "p"
			q := p.proxy(SOCKS5)
			q.User, q.Password = "", ""
			return q
		}, Password, apperr.ProxyFailed},
		{"SOCKS4 user", func(p *fakeProxy) Proxy { p.user = "u"; q := p.proxy(SOCKS4a); q.User = "x"; return q }, Password, apperr.ProxyFailed},
		{"HTTP 502", func(p *fakeProxy) Proxy { p.fail = 1; return p.proxy(HTTP) }, Unreachable, apperr.Offline},
		{"SOCKS5 unreachable", func(p *fakeProxy) Proxy { p.fail = 4; return p.proxy(SOCKS5) }, Unreachable, apperr.Offline},
		{"SOCKS5 rules", func(p *fakeProxy) Proxy { p.fail = 2; return p.proxy(SOCKS5) }, Denied, apperr.ProxyFailed},
		{"SOCKS4 unreachable", func(p *fakeProxy) Proxy { p.fail = 1; return p.proxy(SOCKS4a) }, Unreachable, apperr.Offline},
	} {
		p := startProxy(t, to, nil)
		cfg := Config{Mode: Manual, Proxy: c.set(p)}
		_, err := get(using(cfg).Transport(trusting(srv)), "https://example.com/")
		if reasonOf(err) != c.want || apperr.CodeOf(err) != c.code {
			t.Errorf("%s: %v (%s, %s), want %s, %s", c.name, err, reasonOf(err), apperr.CodeOf(err), c.want, c.code)
		}
		if err != nil && (strings.Contains(err.Error(), "127.0.0.1") || strings.Contains(err.Error(), "secret")) {
			t.Errorf("%s: the error names the proxy: %v", c.name, err)
		}
		if rep := New().Test(context.Background(), cfg, "https://example.com/"); rep.Reason != c.want || !rep.Proxy || rep.AtProxy != (c.code == apperr.ProxyFailed) {
			t.Errorf("%s: the test says %+v", c.name, rep)
		}
	}
	// Canceled is canceled, not a proxy's failure.
	p := startProxy(t, to, nil)
	p.mute = true
	proxyWait.Store(int64(time.Minute))
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.com/", nil)
	if _, err := using(Config{Mode: Manual, Proxy: p.proxy(SOCKS5)}).Transport(nil).RoundTrip(req); !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
}

// A change applies to the next request: not even an open HTTP/2 connection of
// the setting before is used, and this device is reached directly always.
func TestLiveChange(t *testing.T) {
	srv := site(t)
	to := srv.Listener.Addr().String()
	one, two := startProxy(t, to, nil), startProxy(t, to, nil)
	r := New()
	tr := r.Transport(trusting(srv))
	pinned := tr.Over("tcp4")
	for i, p := range []*fakeProxy{one, two, one} {
		r.Use(Config{Mode: Manual, Proxy: p.proxy([]string{HTTP, SOCKS5, SOCKS4a}[i])})
		for _, tr := range []http.RoundTripper{tr, tr, pinned} {
			if _, err := get(tr, "https://example.com/"); err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(one.seen()) != 4 || len(two.seen()) != 2 {
		t.Errorf("asked %q and %q: want a connection for each transport and setting", one.seen(), two.seen())
	}
	if _, err := get(tr, srv.URL); err != nil || len(one.seen()) != 4 {
		t.Errorf("this device: %v, the proxy was asked %q", err, one.seen())
	}
	r.Use(Config{Mode: None})
	if u, err := r.For(&url.URL{Scheme: "https", Host: "example.com"}); u != nil || err != nil {
		t.Errorf("without a proxy: %v, %v", u, err)
	}
}

// The system's proxy is asked anew for each request, and never in the other
// modes.
func TestSystem(t *testing.T) {
	srv := site(t)
	p := startProxy(t, srv.Listener.Addr().String(), nil)
	r := New()
	var now *url.URL
	asked := 0
	r.System = func(*http.Request) (*url.URL, error) { asked++; return now, nil }
	for _, raw := range []string{"http://" + p.addr, "socks5://" + p.addr} {
		now, _ = url.Parse(raw)
		if _, err := get(r.Transport(trusting(srv)), "https://example.com/"); err != nil {
			t.Errorf("%s: %v", raw, err)
		}
	}
	if asked != 2 || len(p.seen()) != 2 {
		t.Errorf("the system was asked %d times, its proxy %q", asked, p.seen())
	}
	u, err := r.For(&url.URL{Scheme: "https", Host: "example.com"})
	if err != nil || u.String() != "socks5h://"+p.addr {
		t.Errorf("for a program: %v, %v", u, err)
	}
	r.Use(Config{Mode: Manual, Proxy: p.proxy(HTTP), Bypass: []string{"example.com"}})
	if u, err := r.For(&url.URL{Scheme: "https", Host: "example.com"}); u != nil || err != nil || asked != 3 {
		t.Errorf("a host of the list: %v, %v; the system was asked %d times", u, err, asked)
	}
}

type fakeSecrets struct {
	m   map[string][]byte
	err error
}

func (f *fakeSecrets) Get(k string) ([]byte, error) {
	if v, ok := f.m[k]; ok && f.err == nil {
		return v, nil
	}
	return nil, errors.New("none")
}
func (f *fakeSecrets) Set(k string, v []byte) error {
	if f.err == nil {
		f.m[k] = v
	}
	return f.err
}
func (f *fakeSecrets) Delete(k string) error { delete(f.m, k); return f.err }

// The password outlives a restart in the system's store, goes to the account
// it was given for alone, and without a store lasts for the run.
func TestPassword(t *testing.T) {
	site := &url.URL{Scheme: "https", Host: "example.com"}
	password := func(r *Route) string {
		u, err := r.For(site)
		if err != nil {
			t.Fatal(err)
		}
		pw, _ := u.User.Password()
		return pw
	}
	store := &fakeSecrets{m: map[string][]byte{}}
	with := Config{Mode: Manual, Proxy: Proxy{HTTP, "h", 80, "u", "pw"}}
	without := with
	without.Proxy.Password = ""
	r := &Route{Secrets: store}
	r.Use(with)
	if err := r.Remember(with.Proxy); err != nil {
		t.Fatal(err)
	}
	if r.Config().Proxy.Password != "" {
		t.Error("the settings in use tell the password")
	}
	again := &Route{Secrets: store}
	again.Use(without)
	if got := password(again); got != "pw" {
		t.Errorf("after a restart the password is %q", got)
	}
	for _, other := range []Proxy{{HTTP, "evil", 80, "u", ""}, {HTTP, "h", 81, "u", ""}, {HTTP, "h", 80, "v", ""}} {
		again.Use(Config{Mode: Manual, Proxy: other})
		if got := password(again); got != "" {
			t.Errorf("%+v gets the password", other)
		}
	}
	if err := r.Remember(without.Proxy); err != nil || len(store.m) != 1 {
		t.Errorf("saving another setting lost the password: %v", err)
	}
	if err := r.Remember(Proxy{HTTP, "h", 80, "", ""}); err != nil || len(store.m) != 0 {
		t.Errorf("without a user it is still kept: %v", err)
	}
	for _, r := range []*Route{{}, {Secrets: &fakeSecrets{err: errors.ErrUnsupported}}} {
		r.Use(with)
		if err := r.Remember(with.Proxy); !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("no store: %v", err)
		}
		r.Use(without)
		if got := password(r); got != "pw" {
			t.Errorf("in the same run the password is %q", got)
		}
	}
}

// dnsServer answers every A question with ips and AAAA with none.
func dnsServer(t *testing.T, ttl uint32, ips ...string) (*httptest.Server, *[]string) {
	var mu sync.Mutex
	asked := &[]string{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q, _ := io.ReadAll(r.Body)
		if r.Header.Get("Content-Type") != "application/dns-message" || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			return
		}
		kind := binary.BigEndian.Uint16(q[len(q)-4:])
		mu.Lock()
		*asked = append(*asked, fmt.Sprintf("%s %d", q[12:len(q)-5], kind))
		mu.Unlock()
		msg := bytes.Clone(q)
		msg[2], msg[3] = 0x81, 0x80
		if len(ips) == 0 {
			msg[3] = 0x83 // no such name
		}
		n := 0
		record := func(kind uint16, data []byte) {
			n++
			msg = append(msg, 0xc0, 12)
			msg = binary.BigEndian.AppendUint16(msg, kind)
			msg = binary.BigEndian.AppendUint16(msg, 1)
			msg = binary.BigEndian.AppendUint32(msg, ttl)
			msg = append(binary.BigEndian.AppendUint16(msg, uint16(len(data))), data...)
		}
		if len(ips) > 0 {
			record(5, []byte{1, 'c', 0xc0, 12}) // a CNAME before the addresses
		}
		for _, s := range ips {
			if ip := netip.MustParseAddr(s); kind == typeA {
				record(typeA, ip.AsSlice())
			}
		}
		binary.BigEndian.PutUint16(msg[6:], uint16(n))
		w.Write(msg)
	}))
	t.Cleanup(srv.Close)
	return srv, asked
}

func usingDNS(srv *httptest.Server, cfg Config) *Route {
	cfg.DNS, cfg.DNSURL = CustomDNS, srv.URL+"/dns-query"
	r := using(cfg)
	r.now.Load().dns.hc.Transport.(*http.Transport).TLSClientConfig = trusting(srv).TLSClientConfig
	return r
}

func TestDNSOverHTTPS(t *testing.T) {
	srv := site(t)
	var dialed []netip.Addr
	dialIPs = func(ctx context.Context, ips []netip.Addr, port string) (net.Conn, error) {
		dialed = ips
		return net.Dial("tcp", srv.Listener.Addr().String())
	}
	defer func() { dialIPs = dialAny }()
	dns, asked := dnsServer(t, 60, "192.0.2.1", "0.0.0.0", "127.0.0.1", "192.0.2.2")
	r := usingDNS(dns, Config{Mode: None})
	base := trusting(srv)
	base.DisableKeepAlives = true
	for range 2 {
		if got, err := get(r.Transport(base), "https://example.com/"); err != nil || !strings.HasPrefix(got, "example.com") {
			t.Fatalf("%q, %v", got, err)
		}
	}
	if want := []netip.Addr{netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2")}; !slices.Equal(dialed, want) {
		t.Errorf("connected to %v, want %v", dialed, want)
	}
	count := func(kind string) (n int) {
		for _, a := range *asked {
			if strings.HasSuffix(a, kind) {
				n++
			}
		}
		return n
	}
	if count(" 1") != 1 || !strings.Contains((*asked)[0], "example\x03com") {
		t.Errorf("asked %q: the address holds for a minute", *asked)
	}
	d := r.now.Load().dns
	d.now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	get(r.Transport(base), "https://example.com/")
	if count(" 1") != 2 {
		t.Errorf("asked %q after the address ran out", *asked)
	}

	// Only the version of IP wanted is asked for.
	*asked = nil
	four := usingDNS(dns, Config{Mode: None, IP: IPv4})
	get(four.Transport(base).Over("tcp6"), "https://example.com/")
	if count(" 1") != 1 || count(" 28") != 0 {
		t.Errorf("IPv4 only asked %q", *asked)
	}

	// A proxy resolves the names itself: the resolver hears nothing.
	*asked = nil
	p := startProxy(t, srv.Listener.Addr().String(), nil)
	if _, err := get(usingDNS(dns, Config{Mode: Manual, Proxy: p.proxy(SOCKS5)}).Transport(base), "https://example.com/"); err != nil || len(*asked) != 0 {
		t.Errorf("%v; asked %q", err, *asked)
	}
	// All but SOCKS4, which takes only addresses.
	if _, err := get(usingDNS(dns, Config{Mode: Manual, Proxy: p.proxy(SOCKS4)}).Transport(base), "https://example.com/"); err != nil || !slices.Contains(p.seen(), "192.0.2.1:443") {
		t.Errorf("%v; the proxy was asked %q", err, p.seen())
	}
}

// A resolver that fails is an error, not a reason to ask the system.
func TestDNSFails(t *testing.T) {
	dialIPs = func(context.Context, []netip.Addr, string) (net.Conn, error) {
		t.Error("a connection was made")
		return nil, os.ErrInvalid
	}
	defer func() { dialIPs = dialAny }()
	check := func(name string, r *Route, want Reason) {
		t.Helper()
		_, err := get(r.Transport(nil), "https://localhost.example/")
		if reasonOf(err) != want || apperr.CodeOf(err) != apperr.NameFailed {
			t.Errorf("%s: %v", name, err)
		}
	}
	none, _ := dnsServer(t, 60)
	check("no such name", usingDNS(none, Config{Mode: None}), NoName)
	blocked, _ := dnsServer(t, 60, "0.0.0.0")
	check("blocked", usingDNS(blocked, Config{Mode: None}), NoName)
	down, _ := dnsServer(t, 60)
	r := usingDNS(down, Config{Mode: None})
	down.Close()
	check("down", r, Resolver)
	wrong := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "<html>hello</html>") }))
	defer wrong.Close()
	check("not a resolver", usingDNS(wrong, Config{Mode: None}), Resolver)
	check("no address", using(Config{Mode: None, DNS: CustomDNS, DNSURL: "http://x"}), Resolver)
	if _, err := get(using(Config{Mode: None}).Transport(nil), "https://127.0.0.1:1/"); apperr.CodeOf(err) == apperr.NameFailed {
		t.Error("an address needs no resolver")
	}
}

func TestReadAnswerNeverPanics(t *testing.T) {
	msg, _ := newQuery(question{"www.example.com", typeA})
	msg[2], msg[7] = 0x80, 2
	msg = append(msg, 0xc0, 12, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4, 192, 0, 2, 1, 0xc0, 12, 0, 1, 0, 1, 0, 0, 0, 5, 0, 4, 192, 0, 2, 2)
	ips, ttl, err := readAnswer(msg, typeA)
	if err != nil || len(ips) != 2 || ttl != 5*time.Second {
		t.Fatalf("%v, %v, %v", ips, ttl, err)
	}
	for i := range msg {
		readAnswer(msg[:i], typeA)
		for _, b := range []byte{0, 0x3f, 0x80, 0xff} {
			odd := bytes.Clone(msg)
			odd[i] = b
			readAnswer(odd, typeA)
		}
	}
	for _, bad := range []string{"", "a..b", strings.Repeat("a", 64) + ".b", strings.Repeat("abc.", 70) + "d"} {
		if _, err := newQuery(question{bad, typeA}); err == nil {
			t.Errorf("%q is asked", bad)
		}
	}
}

func TestDialAny(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	// The first refuses, as an IPv6 that leads nowhere does.
	conn, err := dialAny(context.Background(), []netip.Addr{netip.MustParseAddr("::1"), netip.MustParseAddr("127.0.0.1")}, port)
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	ln.Close()
	if _, err := dialAny(context.Background(), []netip.Addr{netip.MustParseAddr("127.0.0.1")}, port); reasonOf(err) != Refused {
		t.Errorf("%v", err)
	}
}

func TestTest(t *testing.T) {
	srv := site(t)
	if rep := New().Test(context.Background(), Config{Mode: None}, srv.URL); rep.Reason != Unreachable || rep.Proxy {
		t.Errorf("an untrusted certificate: %+v", rep)
	}
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	defer plain.Close()
	r := New()
	if rep := r.Test(context.Background(), Config{Mode: Manual, Proxy: Proxy{Kind: HTTP}}, plain.URL); rep.Reason != "" || rep.Proxy || rep.Took < 0 { // 0 on a clock with coarse steps
		t.Errorf("%+v", rep)
	}
	if r.Config().Mode != System {
		t.Error("a test changed the settings in use")
	}
}

// The version of IP is that of the way to the proxy too, but for one on this
// device.
func TestVersionOfTheWayToTheProxy(t *testing.T) {
	srv := site(t)
	p := startProxy(t, srv.Listener.Addr().String(), nil)
	at := p.proxy(HTTP)
	if _, err := get(using(Config{Mode: Manual, IP: IPv6, Proxy: at}).Transport(trusting(srv)), "https://example.com/"); err != nil {
		t.Errorf("a proxy on this device: %v", err)
	}
	// 0.0.0.0 leads here as well, but is an IPv4 address like any other.
	ln, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		t.Skip(err)
	}
	defer ln.Close()
	var met sync.WaitGroup
	taken := make(chan struct{}, 4)
	met.Go(func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			conn.Close()
			taken <- struct{}{}
		}
	})
	defer met.Wait()
	defer ln.Close()
	at.Host, at.Port = "0.0.0.0", ln.Addr().(*net.TCPAddr).Port
	for _, site := range []string{"https://example.com/", "http://example.com/"} {
		if _, err := get(using(Config{Mode: Manual, IP: IPv6, Proxy: at}).Transport(nil), site); reasonOf(err) != Unreachable || !ofProxy(err) {
			t.Errorf("%s: %v", site, err)
		}
	}
	select {
	case <-taken:
		t.Error("IPv6 only, and an IPv4 proxy was reached")
	case <-time.After(100 * time.Millisecond):
	}
}

// A request in the clear goes whole to a proxy over TLS too, and one whose
// certificate is not its own is the proxy's failure, told without its name.
func TestPlainRequestOverTLS(t *testing.T) {
	srv := site(t)
	p := startProxy(t, "", &tls.Config{Certificates: srv.TLS.Certificates, NextProtos: []string{"h2", "http/1.1"}})
	p.user, p.password = "u", "p"
	r := using(Config{Mode: Manual, Proxy: p.proxy(HTTPS)})
	for _, site := range []string{"http://pictures.example/a.jpg", "https://pictures.example/a.jpg"} {
		_, err := get(r.Transport(nil), site)
		if reasonOf(err) != Speech || apperr.CodeOf(err) != apperr.ProxyFailed || strings.Contains(err.Error(), "127.0.0.1") || strings.Contains(err.Error(), "x509") {
			t.Errorf("%s: %v", site, err)
		}
	}
	proxyRoots = trusting(srv).TLSClientConfig.RootCAs
	defer func() { proxyRoots = nil }()
	if got, err := get(r.Transport(nil), "http://pictures.example/a.jpg"); err != nil || got != "plain" {
		t.Errorf("%q, %v", got, err)
	}
}

// A program asks other hosts than its page's: a page on the list is reached
// without the proxy, and nothing else with it.
func TestProgram(t *testing.T) {
	const proxy = "http://p.example:80"
	page := &url.URL{Scheme: "https", Host: "www.Example.com"}
	r := New()
	for _, c := range []struct {
		bypass []string
		proxy  string
		except []string
	}{
		{[]string{"*.cdn.test", "other.test", "*.at.test:8443", "a*.test", "10.0.0.0/8"}, proxy, []string{".cdn.test"}},
		{[]string{"www.example.com", ".cdn.test"}, proxy, []string{".cdn.test", "www.example.com"}},
		{[]string{"*example*"}, proxy, []string{"www.example.com"}},
		{[]string{"*"}, "", nil},
	} {
		r.Use(Config{Mode: Manual, Proxy: Proxy{Kind: HTTP, Host: "p.example", Port: 80}, Bypass: c.bypass})
		u, except, err := r.Program(page)
		if u == nil {
			u = &url.URL{}
		}
		if err != nil || u.String() != c.proxy || !slices.Equal(except, c.except) {
			t.Errorf("%q: %v, %q, %v", c.bypass, u, except, err)
		}
	}
	r.Use(Config{Mode: Manual, Bypass: []string{"www.example.com"}})
	if _, _, err := r.Program(page); apperr.CodeOf(err) != apperr.ProxyFailed {
		t.Errorf("a proxy without an address: %v", err)
	}
	r.Use(Config{Mode: None})
	if u, except, err := r.Program(page); u != nil || except != nil || err != nil {
		t.Errorf("no proxy: %v, %q, %v", u, except, err)
	}
}

// What a proxy or a resolver answers never hangs a request or passes for a
// way to the site, however it is cut or bent.
func TestHostileAnswers(t *testing.T) {
	old := proxyWait.Load()
	proxyWait.Store(int64(400 * time.Millisecond))
	defer func() { proxyWait.Store(old) }()
	long := strings.Repeat("X-A: "+strings.Repeat("a", 1000)+"\r\n", 200)
	for name, c := range map[string]struct{ kind, answer string }{
		"endless header":         {HTTP, "HTTP/1.1 200 OK\r\n" + long},
		"bytes after the answer": {HTTP, "HTTP/1.1 200 OK\r\n\r\nmore"},
		"no status":              {HTTP, "HTTP/1.1\r\n\r\n"},
		"another method":         {SOCKS5, "\x05\x09"},
		"half a reply":           {SOCKS5, "\x05\x00\x05\x00\x00"},
		"unknown address":        {SOCKS5, "\x05\x00\x05\x00\x00\x07\x00\x00\x00\x00"},
		"short name":             {SOCKS5, "\x05\x00\x05\x00\x00\x03\xffabc"},
		"unknown code":           {SOCKS4a, "\x00\x01\x00\x00\x00\x00\x00\x00"},
		"half of SOCKS4":         {SOCKS4a, "\x00\x5a"},
	} {
		for _, hangsUp := range []bool{true, false} {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			closed := make(chan struct{}) // Keepin left no connection open
			go func() {
				defer close(closed)
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				defer conn.Close()
				in := make([]byte, 1)
				conn.Read(in)
				io.WriteString(conn, c.answer)
				if hangsUp {
					conn.(*net.TCPConn).CloseWrite()
				}
				io.Copy(io.Discard, conn)
			}()
			p := (&fakeProxy{addr: ln.Addr().String()}).proxy(c.kind)
			start := time.Now()
			_, err = get(using(Config{Mode: Manual, Proxy: p}).Transport(nil), "https://example.com/")
			if !ofProxy(err) || time.Since(start) > 5*time.Second {
				t.Errorf("%s, hangs up %v: %v after %v", name, hangsUp, err, time.Since(start))
			}
			select {
			case <-closed:
			case <-time.After(5 * time.Second):
				t.Errorf("%s, hangs up %v: the connection stays", name, hangsUp)
			}
			ln.Close()
		}
	}
}

// A connection the proxy breaks later is told without the proxy's address.
func TestBrokenTunnel(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			in := bufio.NewReader(conn)
			if req, err := http.ReadRequest(in); err == nil && req.Method == http.MethodConnect {
				io.WriteString(conn, "HTTP/1.1 200 OK\r\n\r\n")
				in.ReadByte()
			}
			conn.(*net.TCPConn).SetLinger(0) // a reset
			conn.Close()
		}
	}()
	tr := using(Config{Mode: Manual, Proxy: (&fakeProxy{addr: ln.Addr().String()}).proxy(HTTP)}).Transport(nil)
	for _, site := range []string{"https://example.com/", "http://example.com/"} {
		if _, err := get(tr, site); err == nil || strings.Contains(err.Error(), "127.0.0.1") {
			t.Errorf("%s: %v", site, err)
		}
	}
}
