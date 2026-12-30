package ui

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"keepin.my.id/desktop/internal/i18n"
	"keepin.my.id/desktop/internal/netroute"
)

// NetworkHost is what Settings > Network needs of its app.
type NetworkHost struct {
	Route *netroute.Route
	// Lang is the language shown, read in bindings.
	Lang func() i18n.Lang
	// Save has edit change the choice kept in settings.json and returns what
	// is kept then. It tells the user itself when it fails.
	Save func(edit func(*netroute.Config)) (netroute.Config, error)
	// Changed runs once another choice is in use.
	Changed func()
	// Post runs fn on the window's thread, from any goroutine.
	Post func(fn func())
	// Phone tells of Android, where other parts cannot follow the choice.
	Phone bool
}

// NetworkForm is Settings > Network of both apps: what is in use, and the
// fields the user is still writing. A choice made with one press is used at
// once; a proxy, or a resolver of the user's own, once its button is pressed,
// so that half an address never takes the connection away. It belongs to the
// window's thread.
type NetworkForm struct {
	h NetworkHost
	// used is what is in use, without the password.
	used *ui.Signal[netroute.Config]

	Mode, IP, DNS *ui.Signal[string]
	// The fields of the manual proxy.
	Kind, Address, User, Password, Bypass *ui.Signal[string]
	// DNSURL is the user's own resolver.
	DNSURL *ui.Signal[string]
	// Problem is the text (i18n) of what stops the fields from being used,
	// "" for nothing.
	Problem *ui.Signal[string]
	// Session tells that the system keeps no password.
	Session *ui.Signal[bool]
	// Testing is a test under way, and result how the last one went, nil once
	// anything it was about has changed.
	Testing *ui.Signal[bool]
	result  *ui.Signal[*netroute.Report]

	wrote string // the address as last seen, to tell a paste from typing
	turn  int    // the test whose answer counts
	// keep holds the proxy whose password is to be kept next, and keeping is
	// held while one is.
	keep    chan netroute.Proxy
	keeping sync.Mutex
}

// NewNetworkForm makes the form of what is in use.
func NewNetworkForm(h NetworkHost) *NetworkForm {
	cfg := h.Route.Config()
	f := &NetworkForm{h: h, used: ui.NewSignalFunc(cfg, nil),
		Mode: ui.NewSignal(cfg.Mode), IP: ui.NewSignal(cfg.IP), DNS: ui.NewSignal(cfg.DNS),
		Kind: ui.NewSignal(""), Address: ui.NewSignal(""), User: ui.NewSignal(""), Password: ui.NewSignal(""), Bypass: ui.NewSignal(""),
		DNSURL: ui.NewSignal(cfg.DNSURL), Problem: ui.NewSignal(""), Session: ui.NewSignal(false),
		Testing: ui.NewSignal(false), result: ui.NewSignal[*netroute.Report](nil),
		keep: make(chan netroute.Proxy, 1)}
	f.fill(cfg.Proxy)
	f.Bypass.Set(strings.Join(cfg.Direct(), ", "))
	return f
}

// Refresh shows what is in use now, which something else than the form has
// changed.
func (f *NetworkForm) Refresh() {
	cfg := f.h.Route.Config()
	f.used.Set(cfg)
	f.Mode.Set(cfg.Mode)
	f.IP.Set(cfg.IP)
	f.DNS.Set(cfg.DNS)
	f.DNSURL.Set(cfg.DNSURL)
	f.fill(cfg.Proxy)
	f.Bypass.Set(strings.Join(cfg.Direct(), ", "))
	f.changed()
}

// fill writes p into the fields.
func (f *NetworkForm) fill(p netroute.Proxy) {
	if p.Kind == "" {
		p.Kind = netroute.HTTP
	}
	f.Kind.Set(p.Kind)
	f.wrote = p.Address()
	f.Address.Set(f.wrote)
	f.User.Set(p.User)
	f.Password.Set(p.Password)
}

// Text returns a text of the form as a binding.
func (f *NetworkForm) Text(key string) func() string {
	return func() string { return i18n.T(f.h.Lang(), key) }
}

// Modes, Versions, and netroute's Kinds and Resolvers are the choices in the
// order they are offered; the Name functions name them.
func (f *NetworkForm) Modes() []string {
	return []string{netroute.System, netroute.None, netroute.Manual}
}

func (f *NetworkForm) Versions() []string {
	return []string{netroute.AnyIP, netroute.IPv4, netroute.IPv6}
}

func (f *NetworkForm) ModeName(mode string) string {
	if mode == netroute.System {
		mode = "system"
	}
	return i18n.T(f.h.Lang(), "network."+mode)
}

func (f *NetworkForm) VersionName(ip string) string {
	if ip == netroute.AnyIP {
		ip = "any"
	}
	return i18n.T(f.h.Lang(), "network.ip."+ip)
}

// KindName names a kind of proxy, the same in every language.
func KindName(kind string) string {
	if kind == netroute.SOCKS4a {
		return "SOCKS4a"
	}
	return strings.ToUpper(kind)
}

func (f *NetworkForm) ResolverName(dns string) string {
	switch dns {
	case netroute.SystemDNS:
		return i18n.T(f.h.Lang(), "network.dns.off")
	case netroute.CustomDNS:
		return i18n.T(f.h.Lang(), "network.dns.custom")
	}
	return map[string]string{netroute.Cloudflare: "Cloudflare", netroute.Google: "Google", netroute.Quad9: "Quad9", netroute.AdGuard: "AdGuard"}[dns]
}

// Manual reports whether the fields of a manual proxy show, HasPassword
// whether its kind takes a password, and CustomDNS whether the field of a
// resolver shows.
func (f *NetworkForm) Manual() bool { return f.Mode.Get() == netroute.Manual }

func (f *NetworkForm) HasPassword() bool {
	k := f.Kind.Get()
	return k != netroute.SOCKS4 && k != netroute.SOCKS4a
}

func (f *NetworkForm) CustomDNS() bool { return f.DNS.Get() == netroute.CustomDNS }

// SetMode chooses how Keepin connects. A manual proxy given before is used
// again; without one the fields wait for it.
func (f *NetworkForm) SetMode(mode string) {
	f.Mode.Set(mode)
	f.changed()
	cfg := f.used.Peek()
	if cfg.Mode != mode && (mode != netroute.Manual || cfg.Proxy.Address() != "") {
		f.use("", func(c *netroute.Config) { c.Mode = mode })
	}
}

// SetIP chooses the version of IP.
func (f *NetworkForm) SetIP(ip string) {
	f.IP.Set(ip)
	f.changed()
	if f.used.Peek().IP != ip {
		f.use("", func(c *netroute.Config) { c.IP = ip })
	}
}

// SetDNS chooses the resolver; the user's own waits for its address.
func (f *NetworkForm) SetDNS(dns string) {
	f.DNS.Set(dns)
	f.changed()
	cfg := f.used.Peek()
	if cfg.DNS != dns && (dns != netroute.CustomDNS || cfg.DNSURL != "") {
		f.use("", func(c *netroute.Config) { c.DNS = dns })
	}
}

// SetKind chooses the kind of the proxy being written.
func (f *NetworkForm) SetKind(kind string) {
	f.Kind.Set(kind)
	f.changed()
}

// Typed is told of each change of a field. A whole address pasted fills the
// fields it speaks of.
func (f *NetworkForm) Typed() {
	text := f.Address.Peek()
	// One more character is typing: the port may go on.
	pasted := len([]rune(text)) > len([]rune(f.wrote))+1
	f.wrote = text
	if pasted && strings.Contains(text, "://") {
		if p, err := netroute.ParseProxy(text, netroute.Proxy{}); err == nil {
			f.fill(p)
		}
	}
	f.changed()
}

// ResetBypass writes the list Keepin starts with.
func (f *NetworkForm) ResetBypass() {
	f.Bypass.Set(strings.Join(netroute.DefaultBypass(), ", "))
	f.changed()
}

// changed takes back what was said of the fields before.
func (f *NetworkForm) changed() {
	f.turn++
	f.Testing.Set(false)
	f.result.Set(nil)
	f.Problem.Set("")
}

// proxy reads the fields of the manual proxy into cfg.
func (f *NetworkForm) proxy(cfg netroute.Config) (_ netroute.Config, problem string) {
	p, err := netroute.ParseProxy(f.Address.Peek(), netroute.Proxy{Kind: f.Kind.Peek(), User: strings.TrimSpace(f.User.Peek()), Password: f.Password.Peek()})
	if err != nil {
		return cfg, "network.problem.address"
	}
	if p.Kind == netroute.SOCKS4 || p.Kind == netroute.SOCKS4a || p.User == "" {
		p.Password = ""
	}
	list, err := netroute.ParseBypass(f.Bypass.Peek())
	if err != nil {
		return cfg, "network.problem.bypass"
	}
	if slices.Equal(list, netroute.DefaultBypass()) {
		list = nil
	}
	cfg.Mode, cfg.Proxy, cfg.Bypass = netroute.Manual, p, list
	return cfg, ""
}

func (f *NetworkForm) resolver(cfg netroute.Config) (_ netroute.Config, problem string) {
	address, err := netroute.ParseResolver(f.DNSURL.Peek())
	if err != nil {
		return cfg, "network.problem.dns"
	}
	cfg.DNS, cfg.DNSURL = netroute.CustomDNS, address
	return cfg, ""
}

// UseProxy puts the manual proxy as written in use.
func (f *NetworkForm) UseProxy() {
	f.changed()
	cfg, problem := f.proxy(f.used.Peek())
	if problem != "" {
		f.Problem.Set(problem)
		return
	}
	p := cfg.Proxy
	if !f.use(p.Password, func(c *netroute.Config) { c.Mode, c.Proxy, c.Bypass = cfg.Mode, p, cfg.Bypass }) {
		return
	}
	f.fill(netroute.Proxy{Kind: p.Kind, Host: p.Host, Port: p.Port, User: p.User})
	f.remember(p)
}

// remember keeps p's password in the system's store, off the window's
// thread, as the store may ask the user: one at a time, the latest last.
func (f *NetworkForm) remember(p netroute.Proxy) {
	select {
	case <-f.keep: // one not taken yet is out of date
	default:
	}
	f.keep <- p
	go func() {
		f.keeping.Lock()
		defer f.keeping.Unlock()
		select {
		case p := <-f.keep:
			err := f.h.Route.Remember(p)
			if p.Password != "" || p.User == "" { // else the one there stays as it is
				f.h.Post(func() { f.Session.Set(p.Password != "" && err != nil) })
			}
		default: // another took the latest
		}
	}()
}

// UseDNS puts the resolver as written in use.
func (f *NetworkForm) UseDNS() {
	f.changed()
	cfg, problem := f.resolver(f.used.Peek())
	if problem != "" {
		f.Problem.Set(problem)
		return
	}
	if f.use("", func(c *netroute.Config) { c.DNS, c.DNSURL = cfg.DNS, cfg.DNSURL }) {
		f.DNSURL.Set(cfg.DNSURL)
	}
}

// use saves what edit changes and puts it in use from the next connection on,
// with the password just written, if any. What could not be saved is not used
// either: the view goes back to what is.
func (f *NetworkForm) use(password string, edit func(*netroute.Config)) bool {
	cfg, err := f.h.Save(edit)
	if err != nil {
		now := f.used.Peek()
		f.Mode.Set(now.Mode)
		f.IP.Set(now.IP)
		f.DNS.Set(now.DNS)
		return false
	}
	cfg.Proxy.Password = password
	f.h.Route.Use(cfg)
	f.used.Set(f.h.Route.Config())
	if f.h.Changed != nil {
		f.h.Changed()
	}
	return true
}

// ProxyUsed reports whether the manual proxy in use is the one the fields
// show, and DNSUsed the same of the resolver.
func (f *NetworkForm) ProxyUsed() bool {
	now := f.used.Get()
	p, err := netroute.ParseProxy(f.Address.Get(), netroute.Proxy{Kind: f.Kind.Get(), User: strings.TrimSpace(f.User.Get())})
	list, bad := netroute.ParseBypass(f.Bypass.Get())
	return now.Mode == netroute.Manual && err == nil && bad == nil && f.Password.Get() == "" && p == now.Proxy && slices.Equal(list, now.Direct())
}

func (f *NetworkForm) DNSUsed() bool {
	now := f.used.Get()
	address, err := netroute.ParseResolver(f.DNSURL.Get())
	return now.DNS == netroute.CustomDNS && err == nil && address == now.DNSURL
}

// KeepsPassword reports whether an empty password stands for the one the
// proxy in use has: the fields name the same account.
func (f *NetworkForm) KeepsPassword() bool {
	now := f.used.Get().Proxy
	p, err := netroute.ParseProxy(f.Address.Get(), netroute.Proxy{Kind: f.Kind.Get(), User: strings.TrimSpace(f.User.Get())})
	return err == nil && p.User != "" && p == now
}

// Limits says what does not follow the choice shown, "" for nothing.
func (f *NetworkForm) Limits() string {
	mode, dns := f.Mode.Get(), f.DNS.Get()
	var keys []string
	if dns != netroute.SystemDNS {
		// A SOCKS4 proxy takes no names: Keepin asks for those itself.
		if mode != netroute.None && !(mode == netroute.Manual && f.Kind.Get() == netroute.SOCKS4) {
			keys = append(keys, "network.limit.proxydns")
		}
		keys = append(keys, "network.limit.ytdlp")
	}
	if mode != netroute.System || dns != netroute.SystemDNS || f.IP.Get() != netroute.AnyIP {
		if f.h.Phone {
			keys = append(keys, "network.limit.android")
		} else {
			keys = append(keys, "network.limit.preview")
		}
	}
	if f.h.Phone {
		if mode == netroute.Manual && f.Kind.Get() == netroute.HTTPS {
			keys = append(keys, "network.limit.https")
		}
		if !BackgroundFollows(netroute.Config{Mode: mode, DNS: dns}) {
			keys = append(keys, "network.limit.updates")
		}
	}
	l := f.h.Lang()
	texts := make([]string, len(keys))
	for i, k := range keys {
		texts[i] = i18n.T(l, k)
	}
	return strings.Join(texts, "\n")
}

// BackgroundFollows reports whether Android's own request, which looks for an
// update while Keepin is closed, can go the way cfg says: it knows no manual
// proxy and no other DNS.
func BackgroundFollows(cfg netroute.Config) bool {
	return cfg.Mode != netroute.Manual && cfg.DNS == netroute.SystemDNS
}

// Test asks one page by what the fields show, used already or not.
func (f *NetworkForm) Test() {
	f.changed()
	cfg, problem := f.used.Peek(), ""
	cfg.Mode, cfg.IP, cfg.DNS = f.Mode.Peek(), f.IP.Peek(), f.DNS.Peek()
	if cfg.Mode == netroute.Manual {
		cfg, problem = f.proxy(cfg)
	}
	if problem == "" && cfg.DNS == netroute.CustomDNS {
		cfg, problem = f.resolver(cfg)
	}
	if problem != "" {
		f.Problem.Set(problem)
		return
	}
	turn := f.turn
	f.Testing.Set(true)
	go func() {
		rep := f.h.Route.Test(context.Background(), cfg, netroute.TestAddress)
		f.h.Post(func() {
			if turn == f.turn {
				f.Testing.Set(false)
				f.result.Set(&rep)
			}
		})
	}()
}

// Result says how the test went and whether it reached the page, "" while
// there is nothing to say.
func (f *NetworkForm) Result() (text string, ok bool) {
	rep := f.result.Get()
	if rep == nil {
		return "", false
	}
	return reportText(f.h.Lang(), *rep), rep.Reason == ""
}

func reportText(l i18n.Lang, rep netroute.Report) string {
	switch {
	case rep.Reason == "" && rep.Proxy:
		return i18n.F(l, "network.test.proxy", max(1, rep.Took.Milliseconds()))
	case rep.Reason == "":
		return i18n.F(l, "network.test.direct", max(1, rep.Took.Milliseconds()))
	}
	kind := "network.fail."
	if rep.AtProxy {
		kind += "proxy."
	}
	if key := kind + string(rep.Reason); i18n.T(l, key) != key {
		return i18n.T(l, key)
	}
	return i18n.T(l, kind+string(netroute.Unreachable))
}
