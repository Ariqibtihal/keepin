// Package netroute is the one way out for every request Keepin makes: the
// system's proxy, none, or one the user names; IPv4, IPv6 or both; and the
// system's DNS or a resolver asked over HTTPS. A change of the settings
// applies from the next connection on. It is part of the shared core: the
// host tells it the system's proxy and lends it the system's password store.
package netroute

import (
	"errors"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// Modes.
const (
	System = ""
	None   = "none"
	Manual = "manual"
)

// Kinds of proxy. SOCKS5 and SOCKS4a take names and resolve them
// themselves; SOCKS4 takes IPv4 addresses only.
const (
	HTTP    = "http"
	HTTPS   = "https"
	SOCKS5  = "socks5"
	SOCKS4  = "socks4"
	SOCKS4a = "socks4a"
)

// Kinds are the kinds in the order they are offered.
func Kinds() []string { return []string{HTTP, HTTPS, SOCKS5, SOCKS4, SOCKS4a} }

// Versions of IP.
const (
	AnyIP = ""
	IPv4  = "ipv4"
	IPv6  = "ipv6"
)

// Resolvers: the system's, one of those Keepin knows, or the user's own.
const (
	SystemDNS  = ""
	Cloudflare = "cloudflare"
	Google     = "google"
	Quad9      = "quad9"
	AdGuard    = "adguard"
	CustomDNS  = "custom"
)

// Resolvers are the resolvers in the order they are offered.
func Resolvers() []string {
	return []string{SystemDNS, Cloudflare, Google, Quad9, AdGuard, CustomDNS}
}

// Config is the user's choice, as settings.json keeps it. The zero Config
// does as the system does.
type Config struct {
	Mode  string `json:"mode,omitempty"`
	Proxy Proxy  `json:"proxy,omitzero"`
	// Bypass lists the hosts reached without the manual proxy; nil stands
	// for DefaultBypass, which an emptied list does not.
	Bypass []string `json:"bypass,omitzero"`
	IP     string   `json:"ip,omitempty"`
	DNS    string   `json:"dns,omitempty"`
	// DNSURL is CustomDNS's address.
	DNSURL string `json:"dnsUrl,omitempty"`
}

// Proxy is a proxy the user named. It is comparable.
type Proxy struct {
	Kind string `json:"kind,omitempty"`
	Host string `json:"host,omitempty"`
	Port int    `json:"port,omitempty"`
	User string `json:"user,omitempty"`
	// Password is never written to settings.json: the system's password
	// store has it (Route.Remember).
	Password string `json:"-"`
}

// DefaultBypass are the hosts of the user's own network.
func DefaultBypass() []string {
	return []string{"<local>", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "fc00::/7", "fe80::/10"}
}

// Direct are the hosts reached without the manual proxy.
func (c Config) Direct() []string {
	if c.Bypass == nil {
		return DefaultBypass()
	}
	return c.Bypass
}

// Normalize replaces what this Keepin does not know. A manual proxy without
// a usable address stays manual: its requests fail and say so, rather than
// go out by a way the user did not choose. So does a resolver of the user's.
func (c Config) Normalize() Config {
	if c.Mode != None && c.Mode != Manual {
		c.Mode = System
	}
	if !slices.Contains(Kinds(), c.Proxy.Kind) {
		c.Proxy.Kind = HTTP
	}
	if c.Proxy == (Proxy{Kind: HTTP}) {
		c.Proxy = Proxy{}
	}
	if c.IP != IPv4 && c.IP != IPv6 {
		c.IP = AnyIP
	}
	if !slices.Contains(Resolvers(), c.DNS) {
		c.DNS = SystemDNS
	}
	return c
}

// ErrAddress is a proxy's address that does not read "host:port".
var ErrAddress = errors.New("netroute: not a proxy's address")

// ErrResolver is a resolver's address that is not an https:// one.
var ErrResolver = errors.New("netroute: not a resolver's address")

// ErrBypass is an entry of the bypass list that names no host.
var ErrBypass = errors.New("netroute: not a host")

// Address is the proxy's "host:port", "" for one without.
func (p Proxy) Address() string {
	if p.Host == "" || p.Port == 0 {
		return ""
	}
	return net.JoinHostPort(p.Host, strconv.Itoa(p.Port))
}

// valid reports whether the proxy can be asked at all.
func (p Proxy) valid() bool {
	return p.Host != "" && !strings.ContainsAny(p.Host, " \t\r\n/@\\?#%\"'") && p.Port > 0 && p.Port < 1<<16 &&
		!strings.ContainsAny(p.User+p.Password, "\r\n\x00") && slices.Contains(Kinds(), p.Kind)
}

// same reports whether q is the same account at the same proxy.
func (p Proxy) same(q Proxy) bool {
	return p.Kind == q.Kind && strings.EqualFold(p.Host, q.Host) && p.Port == q.Port && p.User == q.User
}

// url writes the proxy as other programs read it, its password included.
func (p Proxy) url() *url.URL {
	u := &url.URL{Scheme: p.Kind, Host: p.Address()}
	if u.Scheme == SOCKS5 {
		u.Scheme = "socks5h" // the proxy resolves the names
	}
	switch {
	case p.Password != "":
		u.User = url.UserPassword(p.User, p.Password)
	case p.User != "":
		u.User = url.User(p.User)
	}
	return u
}

var schemes = map[string]string{"http": HTTP, "https": HTTPS, "socks": SOCKS5, "socks5": SOCKS5, "socks5h": SOCKS5, "socks4": SOCKS4, "socks4a": SOCKS4a}

// ParseProxy reads a proxy's address into p: "host:port", which leaves the
// rest of p as it is, or a full "scheme://user:password@host:port", which
// fills it.
func ParseProxy(text string, p Proxy) (Proxy, error) {
	text = strings.TrimSpace(text)
	if scheme, rest, ok := strings.Cut(text, "://"); ok {
		kind := schemes[strings.ToLower(scheme)]
		if kind == "" {
			return p, ErrAddress
		}
		p.Kind, p.User, p.Password = kind, "", ""
		// A path says nothing of a proxy. The last @ ends the password,
		// which people paste as it is, unescaped.
		text = rest
		if i := strings.LastIndexByte(text, '@'); i >= 0 {
			user, password, _ := strings.Cut(text[:i], ":")
			p.User, p.Password = unescape(user), unescape(password)
			text = text[i+1:]
		}
		text, _, _ = strings.Cut(text, "/")
	}
	host, port, err := net.SplitHostPort(text)
	if err != nil {
		return p, ErrAddress
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return p, ErrAddress
	}
	p.Host, p.Port = host, n
	if p.Kind == "" {
		p.Kind = HTTP
	}
	if !p.valid() || strings.Contains(host, ":") && !isIP(host) {
		return p, ErrAddress
	}
	return p, nil
}

func unescape(s string) string {
	if t, err := url.PathUnescape(s); err == nil {
		return t
	}
	return s
}

func isIP(host string) bool {
	_, err := netip.ParseAddr(host)
	return err == nil
}

// fromURL reads the system's proxy.
func fromURL(u *url.URL) (Proxy, error) {
	p := Proxy{Kind: schemes[strings.ToLower(u.Scheme)], Host: u.Hostname()}
	if u.User != nil {
		p.User = u.User.Username()
		p.Password, _ = u.User.Password()
	}
	p.Port, _ = strconv.Atoi(u.Port())
	if u.Port() == "" {
		p.Port = map[string]int{HTTP: 80, HTTPS: 443}[p.Kind]
		if p.Port == 0 {
			p.Port = 1080
		}
	}
	if !p.valid() {
		return p, ErrAddress
	}
	return p, nil
}

// ParseResolver reads the address of a resolver over HTTPS (RFC 8484).
func ParseResolver(text string) (string, error) {
	text = strings.TrimSuffix(strings.TrimSpace(text), "{?dns}")
	u, err := url.Parse(text)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return "", ErrResolver
	}
	return u.String(), nil
}
