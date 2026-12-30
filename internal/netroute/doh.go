package netroute

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
)

// known are the resolvers Keepin offers, with their own addresses: asking the
// system's DNS for them would tell it who is asked.
var known = map[string]struct {
	url string
	ips []string
}{
	Cloudflare: {"https://cloudflare-dns.com/dns-query", []string{"1.1.1.1", "2606:4700:4700::1111", "1.0.0.1", "2606:4700:4700::1001"}},
	Google:     {"https://dns.google/dns-query", []string{"8.8.8.8", "2001:4860:4860::8888", "8.8.4.4", "2001:4860:4860::8844"}},
	Quad9:      {"https://dns.quad9.net/dns-query", []string{"9.9.9.9", "2620:fe::fe", "149.112.112.112", "2620:fe::9"}},
	AdGuard:    {"https://dns.adguard-dns.com/dns-query", []string{"94.140.14.14", "2a10:50c0::ad1:ff", "94.140.15.15", "2a10:50c0::ad2:ff"}},
}

const (
	dnsWait   = 10 * time.Second
	maxAnswer = 64 << 10
	maxKept   = 256
	leastTTL  = 10 * time.Second
	mostTTL   = time.Hour
	typeA     = 1
	typeAAAA  = 28
)

// resolver asks a server for names over HTTPS (RFC 8484). It never falls back
// to the system's DNS: a server that does not answer is an error.
type resolver struct {
	url string // "" for an address that does not read
	hc  *http.Client
	now func() time.Time

	mu   sync.Mutex
	kept map[question]answer
}

type question struct {
	name string
	kind uint16
}

type answer struct {
	ips   []netip.Addr
	until time.Time
}

// newResolver returns the resolver of cfg, nil for the system's.
func newResolver(cfg Config) *resolver {
	if cfg.DNS == SystemDNS {
		return nil
	}
	d := &resolver{now: time.Now, kept: map[question]answer{}}
	server, ok := known[cfg.DNS]
	d.url = server.url
	if !ok {
		d.url, _ = ParseResolver(cfg.DNSURL)
	}
	var ips []netip.Addr
	for _, s := range server.ips {
		if ip := netip.MustParseAddr(s); cfg.IP == AnyIP || ip.Is4() == (cfg.IP == IPv4) {
			ips = append(ips, ip)
		}
	}
	network := any4or6((&state{cfg: cfg}).network(""))
	d.hc = &http.Client{
		Timeout:       dnsWait,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			ForceAttemptHTTP2:   true,
			TLSHandshakeTimeout: dnsWait,
			IdleConnTimeout:     30 * time.Second,
			HTTP2:               &http.HTTP2Config{SendPingTimeout: 10 * time.Second, PingTimeout: 5 * time.Second},
			DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
				if len(ips) == 0 {
					// The name of the user's own server: only the system knows it.
					return dialer().DialContext(ctx, network, addr)
				}
				_, port := split(addr)
				return dialAny(ctx, ips, port)
			},
		},
	}
	return d
}

func (d *resolver) forget() {
	d.mu.Lock()
	clear(d.kept)
	d.mu.Unlock()
	d.hc.CloseIdleConnections()
}

// lookup returns the addresses of host for network: "tcp4", "tcp6" or "tcp"
// for both.
func (d *resolver) lookup(ctx context.Context, host, network string) (ips []netip.Addr, err error) {
	if tr := httptrace.ContextClientTrace(ctx); tr != nil {
		if tr.DNSStart != nil {
			tr.DNSStart(httptrace.DNSStartInfo{Host: host})
		}
		if tr.DNSDone != nil {
			defer func() { tr.DNSDone(httptrace.DNSDoneInfo{Err: err}) }()
		}
	}
	kinds := map[string][]uint16{"tcp4": {typeA}, "tcp6": {typeAAAA}}[network]
	if kinds == nil {
		kinds = []uint16{typeAAAA, typeA}
	}
	found, errs := make([][]netip.Addr, len(kinds)), make([]error, len(kinds))
	var wg sync.WaitGroup
	for i, kind := range kinds {
		wg.Go(func() { found[i], errs[i] = d.ask(ctx, question{strings.ToLower(strings.TrimSuffix(host, ".")), kind}) })
	}
	wg.Wait()
	// The families in turns, so that one that is not reached costs little.
	for i := range max(len(found[0]), len(found[len(found)-1])) {
		for _, of := range found {
			if i < len(of) {
				ips = append(ips, of[i])
			}
		}
	}
	switch {
	case len(ips) > 0:
		return ips, nil
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.Join(errs...) != nil:
		return nil, failed(false, Resolver)
	}
	return nil, failed(false, NoName)
}

// ask returns the addresses of one kind, none for a name without any.
func (d *resolver) ask(ctx context.Context, q question) ([]netip.Addr, error) {
	d.mu.Lock()
	a, ok := d.kept[q]
	d.mu.Unlock()
	if ok && d.now().Before(a.until) {
		return a.ips, nil
	}
	if d.url == "" {
		return nil, ErrResolver
	}
	msg, err := newQuery(q)
	if err != nil {
		return nil, nil // no name of the DNS
	}
	// Its own context: what traces the site's connection is not told of this.
	own, cancel := context.WithTimeout(context.Background(), dnsWait)
	defer cancel()
	defer context.AfterFunc(ctx, cancel)()
	req, err := http.NewRequestWithContext(own, http.MethodPost, d.url, bytes.NewReader(msg))
	if err != nil {
		return nil, ErrResolver
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")
	req.Header.Set("User-Agent", "") // the server need not know who asks
	res, err := d.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, ErrResolver
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
	if err != nil {
		return nil, err
	}
	ips, ttl, err := readAnswer(body, q.kind)
	if err != nil {
		return nil, err
	}
	if len(ips) > 0 {
		d.mu.Lock()
		if len(d.kept) >= maxKept {
			clear(d.kept)
		}
		d.kept[q] = answer{ips, d.now().Add(min(max(ttl, leastTTL), mostTTL))}
		d.mu.Unlock()
	}
	return ips, nil
}

// newQuery writes a DNS message that asks q (RFC 1035).
func newQuery(q question) ([]byte, error) {
	if len(q.name) > 253 {
		return nil, ErrBypass
	}
	msg := []byte{0, 0, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0} // ID 0, recursion wanted, one question
	for label := range strings.SplitSeq(q.name, ".") {
		if label == "" || len(label) > 63 {
			return nil, ErrBypass
		}
		msg = append(append(msg, byte(len(label))), label...)
	}
	msg = append(msg, 0)
	msg = binary.BigEndian.AppendUint16(msg, q.kind)
	return binary.BigEndian.AppendUint16(msg, 1), nil
}

var errMessage = errors.New("netroute: a DNS answer that does not read")

// readAnswer returns the addresses of kind in msg and how long they hold. A
// name that does not exist has none.
func readAnswer(msg []byte, kind uint16) ([]netip.Addr, time.Duration, error) {
	if len(msg) < 12 || msg[2]&0x80 == 0 {
		return nil, 0, errMessage
	}
	switch msg[3] & 0xf {
	case 0, 3: // found, or no such name
	default:
		return nil, 0, errMessage
	}
	questions, answers := binary.BigEndian.Uint16(msg[4:]), binary.BigEndian.Uint16(msg[6:])
	rest := msg[12:]
	for range questions {
		if rest = skipName(rest); len(rest) < 4 {
			return nil, 0, errMessage
		}
		rest = rest[4:]
	}
	var ips []netip.Addr
	ttl := mostTTL
	for range answers {
		if rest = skipName(rest); len(rest) < 10 {
			return nil, 0, errMessage
		}
		is, class := binary.BigEndian.Uint16(rest), binary.BigEndian.Uint16(rest[2:])
		holds := time.Duration(binary.BigEndian.Uint32(rest[4:])) * time.Second
		size := int(binary.BigEndian.Uint16(rest[8:]))
		if rest = rest[10:]; len(rest) < size {
			return nil, 0, errMessage
		}
		ttl = min(ttl, holds)
		if ip, ok := netip.AddrFromSlice(rest[:size]); ok && is == kind && class == 1 && ip.Is4() == (kind == typeA) &&
			// A filtering server answers so for a name it blocks; this device
			// itself is never the site.
			!ip.IsUnspecified() && !ip.Unmap().IsLoopback() && !slices.Contains(ips, ip) {
			ips = append(ips, ip)
		}
		rest = rest[size:]
	}
	return ips, ttl, nil
}

// skipName returns what follows the name msg begins with, nil when none does.
func skipName(msg []byte) []byte {
	for len(msg) > 0 {
		switch n := int(msg[0]); {
		case n == 0:
			return msg[1:]
		case n >= 0xc0: // the rest of the name is elsewhere
			if len(msg) < 2 {
				return nil
			}
			return msg[2:]
		case n > 63 || len(msg) <= n:
			return nil
		default:
			msg = msg[1+n:]
		}
	}
	return nil
}
