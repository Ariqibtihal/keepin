package netroute

import (
	"cmp"
	"net"
	"net/netip"
	"net/url"
	"strings"
)

// ParseBypass reads a list of hosts, apart by commas, semicolons, spaces or
// lines: "<local>" for names without a dot, a name with * for any
// characters, ".example.com" for all below it, an address, a network as
// 10.0.0.0/8, and any but the network with a port. It returns an empty
// list, never nil, for an empty text.
func ParseBypass(text string) ([]string, error) {
	list := []string{}
	for _, e := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(",; \t\r\n", r) }) {
		e = strings.ToLower(e)
		if _, err := parseRule(e); err != nil {
			return nil, err
		}
		list = append(list, e)
	}
	return list, nil
}

// rule is one entry of the list.
type rule struct {
	local  bool
	prefix netip.Prefix // of a network or an address
	glob   string
	port   string // "" for any
}

func parseRule(e string) (rule, error) {
	if e == "<local>" {
		return rule{local: true}, nil
	}
	if strings.Contains(e, "/") {
		p, err := netip.ParsePrefix(e)
		if err != nil {
			return rule{}, ErrBypass
		}
		return rule{prefix: p.Masked()}, nil
	}
	var r rule
	host := e
	if h, port, err := net.SplitHostPort(e); err == nil {
		host, r.port = h, port
	}
	host = strings.TrimSuffix(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"), ".")
	if ip, err := netip.ParseAddr(host); err == nil {
		r.prefix = netip.PrefixFrom(ip.Unmap(), ip.Unmap().BitLen())
		return r, nil
	}
	if strings.HasPrefix(host, ".") {
		host = "*" + host
	}
	if host == "" || strings.ContainsAny(host, "<>@:?#[]\\\"'%") {
		return rule{}, ErrBypass
	}
	r.glob = host
	return r, nil
}

// bypass is a list ready to be asked. What does not read is left out: the
// proxy is used where the list is in doubt.
type bypass []rule

func newBypass(list []string) bypass {
	var b bypass
	for _, e := range list {
		if r, err := parseRule(strings.ToLower(strings.TrimSpace(e))); err == nil {
			b = append(b, r)
		}
	}
	return b
}

// Bypassed reports whether list, written as ParseBypass reads it, has u
// reached without a proxy.
func Bypassed(list []string, u *url.URL) bool { return newBypass(list).has(u) }

// has reports whether u is reached directly.
func (b bypass) has(u *url.URL) bool {
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	port := portOf(u)
	ip, err := netip.ParseAddr(host)
	named := err != nil
	for _, r := range b {
		if r.port != "" && r.port != port {
			continue
		}
		switch {
		case r.local:
			if named && !strings.Contains(host, ".") {
				return true
			}
		case r.glob != "":
			if matches(r.glob, host) {
				return true
			}
		case !named && r.prefix.Contains(ip.Unmap()):
			return true
		}
	}
	return false
}

// names are the domains of b, as no_proxy writes them, and "*" for all hosts.
// A name alone is left out: no_proxy would take all below it too.
func (b bypass) names() (list []string) {
	for _, r := range b {
		domain, ok := strings.CutPrefix(r.glob, "*")
		if ok && r.port == "" && (domain == "" || domain[0] == '.' && !strings.Contains(domain, "*")) {
			list = append(list, cmp.Or(domain, "*"))
		}
	}
	return list
}

func portOf(u *url.URL) string {
	switch {
	case u.Port() != "":
		return u.Port()
	case u.Scheme == "http":
		return "80"
	}
	return "443"
}

// matches reports whether s fits glob, where * stands for any characters.
func matches(glob, s string) bool {
	parts := strings.Split(glob, "*")
	if len(parts) == 1 {
		return glob == s
	}
	first, last := parts[0], parts[len(parts)-1]
	if len(s) < len(first)+len(last) || !strings.HasPrefix(s, first) || !strings.HasSuffix(s, last) {
		return false
	}
	s = s[len(first) : len(s)-len(last)]
	for _, p := range parts[1 : len(parts)-1] {
		_, rest, ok := strings.Cut(s, p)
		if !ok {
			return false
		}
		s = rest
	}
	return true
}

// loopback reports a host that is this device itself, never asked of a
// proxy or a resolver.
func loopback(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Unmap().IsLoopback()
}
