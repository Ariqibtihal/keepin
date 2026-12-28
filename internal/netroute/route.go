package netroute

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Secrets is the system's password store (mygo.Secrets).
type Secrets interface {
	Get(key string) ([]byte, error)
	Set(key string, value []byte) error
	Delete(key string) error
}

// passwordKey is where the store keeps the proxy's password.
const passwordKey = "proxy"

// Route is the way out in use. Its methods are safe for concurrent use.
type Route struct {
	// System names the system's proxy for a request, nil for none; nil
	// itself, the environment's variables decide as for any Go program. It
	// may block, and is asked for each request. Set it, and Secrets, before
	// the first request.
	System func(*http.Request) (*url.URL, error)
	// Secrets keeps the proxy's password; nil keeps it until Keepin closes.
	Secrets Secrets

	now atomic.Pointer[state]
	mu  sync.Mutex // held while the settings change
	// typed is the proxy whose password was given in this run.
	typed Proxy
}

// state is one setting of the route, never changed once in use.
type state struct {
	cfg      Config
	bypass   bypass
	dns      *resolver // nil: the system's
	password func() string
}

// New returns a route that does as the system does.
func New() *Route {
	r := new(Route)
	r.Use(Config{})
	return r
}

// Use puts cfg in use from the next connection on. A password in it is kept
// for this run (Remember keeps it for the next ones); without one, the one
// known for the same account at the same proxy is used.
func (r *Route) Use(cfg Config) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if cfg.Proxy.Password != "" {
		r.typed = cfg.Proxy
	}
	r.now.Store(r.state(cfg))
}

// state readies cfg. The caller holds r.mu.
func (r *Route) state(cfg Config) *state {
	cfg = cfg.Normalize()
	s := &state{cfg: cfg, bypass: newBypass(cfg.Direct()), dns: newResolver(cfg)}
	switch typed := r.typed; {
	case cfg.Proxy.Password != "":
		s.password = func() string { return cfg.Proxy.Password }
	case typed.same(cfg.Proxy):
		s.password = func() string { return typed.Password }
	default:
		// Read as the first request needs it: the store may take its time.
		s.password = sync.OnceValue(func() string { return r.stored(cfg.Proxy) })
	}
	return s
}

// Config is what is in use, without a password.
func (r *Route) Config() Config {
	cfg := r.now.Load().cfg
	cfg.Proxy.Password = ""
	return cfg
}

// secret is what the store keeps: a password goes to the account it was
// given for and to no other.
type secret struct {
	Proxy    Proxy  `json:"proxy"`
	Password string `json:"password"`
}

func (r *Route) stored(p Proxy) string {
	if r.Secrets == nil || p.User == "" {
		return ""
	}
	b, err := r.Secrets.Get(passwordKey)
	var kept secret
	if err != nil || json.Unmarshal(b, &kept) != nil || !kept.Proxy.same(p) {
		return ""
	}
	return kept.Password
}

// Remember keeps p's password in the system's store for the next runs, or
// removes the one there when p has no user. It may block. An error tells
// that the system keeps none: the password then lasts until Keepin closes.
func (r *Route) Remember(p Proxy) error {
	if r.Secrets == nil {
		if p.Password == "" {
			return nil
		}
		return errors.ErrUnsupported
	}
	if p.User == "" {
		return r.Secrets.Delete(passwordKey)
	}
	if p.Password == "" {
		return nil // the one kept stays
	}
	b, err := json.Marshal(secret{p, p.Password})
	if err != nil {
		return err
	}
	return r.Secrets.Set(passwordKey, b)
}

// Clear removes the password kept in s, as all of Keepin's data goes.
func Clear(s Secrets) error { return s.Delete(passwordKey) }

// Forget drops what was learned on the network the device left.
func (r *Route) Forget() {
	if d := r.now.Load().dns; d != nil {
		d.forget()
	}
}

// IP is the version of IP the user chose, as a dialer names it: "tcp4",
// "tcp6", or "" for any.
func (r *Route) IP() string { return r.now.Load().network("") }

// network is the user's version of IP, or else the pinned one.
func (s *state) network(pinned string) string {
	switch s.cfg.IP {
	case IPv4:
		return "tcp4"
	case IPv6:
		return "tcp6"
	}
	return pinned
}

// For returns the proxy that a program run for the site at u is to use, its
// password included, or nil for none.
func (r *Route) For(u *url.URL) (*url.URL, error) {
	p, err := r.proxy(r.now.Load(), &http.Request{Method: http.MethodGet, URL: u, Host: u.Host, Header: http.Header{}})
	if err != nil || p == nil {
		return nil, err
	}
	return p.url(), nil
}

// Program tells how a program run for the site at u is to go out: by the
// proxy, its password included, or nil for none, and the hosts it reaches
// without it, as the variable no_proxy writes them. It asks other hosts than
// u's too, so a site on the manual proxy's list takes the proxy away from
// itself alone. What no_proxy cannot say, such as a network or a port, goes
// by the proxy.
func (r *Route) Program(u *url.URL) (proxy *url.URL, except []string, err error) {
	s := r.now.Load()
	p, err := r.proxy(s, &http.Request{Method: http.MethodGet, URL: u, Host: u.Host, Header: http.Header{}})
	if err != nil {
		return nil, nil, err
	}
	if s.cfg.Mode == Manual && !loopback(u.Hostname()) {
		except = s.bypass.names()
		if slices.Contains(except, "*") {
			return nil, nil, nil
		}
		if p == nil {
			if p, err = s.manual(); err != nil {
				return nil, nil, err
			}
			except = append(except, strings.ToLower(u.Hostname()))
		}
	}
	if p == nil {
		return nil, nil, nil
	}
	return p.url(), except, nil
}

// manual is the proxy the user named.
func (s *state) manual() (*Proxy, error) {
	p := s.cfg.Proxy
	p.Password = s.password()
	if !p.valid() {
		return nil, failed(true, Address)
	}
	return &p, nil
}

// proxy is the proxy req goes through under s, nil for none.
func (r *Route) proxy(s *state, req *http.Request) (*Proxy, error) {
	if s.cfg.Mode == None || loopback(req.URL.Hostname()) {
		return nil, nil
	}
	if s.cfg.Mode == Manual {
		if s.bypass.has(req.URL) {
			return nil, nil
		}
		return s.manual()
	}
	system := r.System
	if system == nil {
		system = http.ProxyFromEnvironment
	}
	u, err := system(req)
	if err != nil {
		return nil, failed(true, Address)
	}
	if u == nil {
		return nil, nil
	}
	p, err := fromURL(u)
	if err != nil {
		return nil, failed(true, Address)
	}
	return &p, nil
}

// Client returns a client without a time limit of its own, for downloads of
// any size: each step up to the answer is bounded.
func (r *Route) Client() *http.Client {
	return &http.Client{Transport: r.Transport(&http.Transport{
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		IdleConnTimeout:       90 * time.Second,
	})}
}

// Transport sends requests over the route. It keeps the connections of each
// proxy apart, and none of an earlier setting.
type Transport struct {
	route  *Route
	base   *http.Transport // the settings; it makes no connection itself
	pinned string

	mu   sync.Mutex
	at   *state
	open map[string]*http.Transport
}

// Transport returns a transport with base's settings; nil stands for
// http.DefaultTransport's. The route takes the place of base's proxy and
// dialer.
func (r *Route) Transport(base *http.Transport) *Transport {
	if base == nil {
		base = http.DefaultTransport.(*http.Transport)
	}
	return &Transport{route: r, base: base.Clone()}
}

// Over returns another such transport whose direct connections keep to
// network, "tcp4" or "tcp6", unless the user chose a version of IP.
func (t *Transport) Over(network string) http.RoundTripper {
	return &Transport{route: t.route, base: t.base.Clone(), pinned: network}
}

// RoundTrip implements http.RoundTripper. A proxy or a resolver that fails
// gives an *apperr.Error with a *Failure.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	tr, p, err := t.pick(req)
	if err != nil {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, err
	}
	res, err := tr.RoundTrip(req)
	// Without a tunnel the proxy's own refusal comes as the answer.
	if err == nil && p != nil && res.StatusCode == http.StatusProxyAuthRequired {
		res.Body.Close()
		return nil, failed(true, Password)
	}
	return res, err
}

// pick returns the transport for req and the proxy it uses.
func (t *Transport) pick(req *http.Request) (*http.Transport, *Proxy, error) {
	for {
		s := t.route.now.Load()
		p, err := t.route.proxy(s, req)
		if err != nil {
			return nil, nil, err
		}
		t.mu.Lock()
		if t.route.now.Load() != s {
			t.mu.Unlock()
			continue // the settings changed meanwhile
		}
		if t.at != s {
			t.closeLocked()
			t.at, t.open = s, map[string]*http.Transport{}
		}
		tr := t.transportLocked(s, p, req.URL.Scheme)
		t.mu.Unlock()
		return tr, p, nil
	}
}

func (t *Transport) transportLocked(s *state, p *Proxy, scheme string) *http.Transport {
	// Only a request in the clear is given to an HTTP proxy as it is; all
	// else goes through a tunnel.
	whole := p != nil && scheme == "http" && (p.Kind == HTTP || p.Kind == HTTPS)
	key := ""
	if p != nil {
		key = p.url().String()
		if whole {
			key = "whole " + key
		}
	}
	tr := t.open[key]
	if tr != nil {
		return tr
	}
	tr = t.base.Clone()
	tr.Proxy, tr.DialContext, tr.DialTLSContext = nil, nil, nil
	tr.ForceAttemptHTTP2 = true
	switch {
	case whole:
		via := *p
		u := via.url()
		u.Scheme = "http" // reach speaks the TLS of an HTTPS one
		tr.Proxy = http.ProxyURL(u)
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) { return s.reach(ctx, via) }
	case p != nil:
		tr.DialContext = s.through(*p)
	default:
		tr.DialContext = s.direct(t.pinned)
	}
	t.open[key] = tr
	return tr
}

// CloseIdleConnections closes the connections no request uses.
func (t *Transport) CloseIdleConnections() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closeLocked()
}

func (t *Transport) closeLocked() {
	for _, tr := range t.open {
		tr.CloseIdleConnections()
	}
}

func split(addr string) (host, port string) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr, ""
	}
	return host, port
}

func any4or6(network string) string { return cmp.Or(network, "tcp") }
