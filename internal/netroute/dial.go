package netroute

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"sync/atomic"
	"time"
)

// proxyWait, in nanoseconds, bounds the way to a proxy, and that through it to
// the site. Tests shorten it.
var proxyWait atomic.Int64

func init() { proxyWait.Store(int64(30 * time.Second)) }

// proxyRoots are the authorities a proxy over TLS is checked against, nil for
// the system's; tests replace them.
var proxyRoots *x509.CertPool

type dialFunc = func(ctx context.Context, network, addr string) (net.Conn, error)

func dialer() *net.Dialer {
	return &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
}

// direct connects to the site itself.
func (s *state) direct(pinned string) dialFunc {
	return func(ctx context.Context, _, addr string) (net.Conn, error) {
		host, port := split(addr)
		if loopback(host) {
			return dialer().DialContext(ctx, "tcp", addr)
		}
		network := any4or6(s.network(pinned))
		if s.dns == nil || isIP(host) {
			return dialer().DialContext(ctx, network, addr)
		}
		ips, err := s.dns.lookup(ctx, host, network)
		if err != nil {
			return nil, err
		}
		return dialIPs(ctx, ips, port)
	}
}

// dialIPs is dialAny; tests, whose sites are on this device, replace it.
var dialIPs = dialAny

// reach connects to the proxy itself, over the user's version of IP and, to
// one of the HTTPS kind, TLS. The system resolves its name.
func (s *state) reach(ctx context.Context, p Proxy) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(proxyWait.Load()))
	defer cancel()
	network := any4or6(s.network(""))
	if loopback(p.Host) {
		network = "tcp"
	}
	conn, err := dialer().DialContext(ctx, network, p.Address())
	why := reasonOf(err)
	if err == nil {
		conn = nameless{conn}
	}
	if err == nil && p.Kind == HTTPS {
		secure := tls.Client(conn, &tls.Config{ServerName: p.Host, RootCAs: proxyRoots})
		if err = secure.HandshakeContext(ctx); err != nil {
			conn.Close()
			if why = reasonOf(err); why == Unreachable {
				why = Speech
			}
		}
		conn = secure
	}
	switch {
	case err == nil:
		return conn, nil
	case ctx.Err() == context.Canceled:
		return nil, ctx.Err()
	}
	return nil, failed(true, why)
}

// nameless is a connection to a proxy, whose errors do not tell its address:
// they may end in a log.
type nameless struct{ net.Conn }

func (c nameless) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	return n, unnamed(err)
}

func (c nameless) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	return n, unnamed(err)
}

func unnamed(err error) error {
	if e, ok := err.(*net.OpError); ok {
		return &net.OpError{Op: e.Op, Net: e.Net, Err: e.Err}
	}
	return err
}

// through connects to the site through a tunnel of p's.
func (s *state) through(p Proxy) dialFunc {
	return func(ctx context.Context, _, addr string) (net.Conn, error) {
		host, port := split(addr)
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil {
			return nil, failed(false, Unreachable)
		}
		to := target{host: host, port: uint16(n)}
		to.ip, _ = netip.ParseAddr(host)
		to.ip = to.ip.Unmap()
		if p.Kind == SOCKS4 && !to.ip.IsValid() {
			// This kind takes no names: Keepin finds the address.
			if to.ip, err = s.address4(ctx, host); err != nil {
				return nil, err
			}
		}
		ctx, cancel := context.WithTimeout(ctx, time.Duration(proxyWait.Load()))
		defer cancel()
		conn, err := s.reach(ctx, p)
		if err != nil {
			return nil, err
		}
		// The deadline ends a proxy that accepts and then says nothing.
		ends, _ := ctx.Deadline()
		conn.SetDeadline(ends)
		stop := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Unix(1, 0)) })
		err = p.tunnel(conn, to)
		if !stop() && err == nil {
			err = ctx.Err()
		}
		if err != nil {
			conn.Close()
			if ctx.Err() == context.Canceled {
				return nil, ctx.Err()
			}
			why := reasonOf(err)
			if why == Unreachable && !isFailure(err) {
				why = Speech // it hung up
			}
			// The proxy works, but not the way from it to the site.
			return nil, failed(!atSite(err), why)
		}
		conn.SetDeadline(time.Time{})
		return conn, nil
	}
}

func isFailure(err error) bool { _, ok := err.(*Failure); return ok }

func atSite(err error) bool { f, ok := err.(*Failure); return ok && !f.Proxy }

func (s *state) address4(ctx context.Context, host string) (netip.Addr, error) {
	var ips []netip.Addr
	var err error
	if s.dns != nil {
		ips, err = s.dns.lookup(ctx, host, "tcp4")
	} else {
		ips, err = net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
	}
	if err != nil {
		return netip.Addr{}, err
	}
	if len(ips) == 0 {
		return netip.Addr{}, failed(false, NoName)
	}
	return ips[0].Unmap(), nil
}

// target is where a tunnel leads: ip is invalid for a name.
type target struct {
	host string
	ip   netip.Addr
	port uint16
}

// tunnel asks the proxy behind conn for a way to to. A *Failure tells what
// the proxy said; any other error is the connection's.
func (p Proxy) tunnel(conn net.Conn, to target) error {
	switch p.Kind {
	case SOCKS5:
		return p.socks5(conn, to)
	case SOCKS4, SOCKS4a:
		return p.socks4(conn, to)
	}
	return p.connect(conn, to)
}

// connect is HTTP's CONNECT.
func (p Proxy) connect(conn net.Conn, to target) error {
	at := net.JoinHostPort(to.host, strconv.Itoa(int(to.port)))
	req := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: at}, Host: at, Header: http.Header{}}
	req.Header.Set("User-Agent", "") // the proxy need not know who asks
	if p.User != "" || p.Password != "" {
		req.Header.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(p.User+":"+p.Password)))
	}
	if err := req.Write(conn); err != nil {
		return err
	}
	// A proxy's answer has some hundred bytes.
	in := bufio.NewReader(io.LimitReader(conn, 64<<10))
	res, err := http.ReadResponse(in, req)
	if err != nil {
		return err
	}
	switch {
	case res.StatusCode == http.StatusProxyAuthRequired:
		return &Failure{Password, true}
	case res.StatusCode >= 500:
		return &Failure{Unreachable, false}
	case res.StatusCode != http.StatusOK:
		return &Failure{Denied, true}
	case in.Buffered() > 0:
		return &Failure{Speech, true} // the site speaks only once spoken to
	}
	return nil
}

// socks5 is RFC 1928, with the password of RFC 1929.
func (p Proxy) socks5(conn net.Conn, to target) error {
	named := p.User != "" || p.Password != ""
	if len(p.User) > 255 || len(p.Password) > 255 || len(to.host) > 255 {
		return &Failure{Address, true}
	}
	hello := []byte{5, 1, 0}
	if named {
		hello = []byte{5, 2, 0, 2}
	}
	if _, err := conn.Write(hello); err != nil {
		return err
	}
	var b [4]byte
	if _, err := io.ReadFull(conn, b[:2]); err != nil {
		return err
	}
	switch {
	case b[0] != 5:
		return &Failure{Speech, true}
	case b[1] == 2 && named:
		ask := append([]byte{1, byte(len(p.User))}, p.User...)
		ask = append(append(ask, byte(len(p.Password))), p.Password...)
		if _, err := conn.Write(ask); err != nil {
			return err
		}
		if _, err := io.ReadFull(conn, b[:2]); err != nil {
			return err
		}
		if b[1] != 0 {
			return &Failure{Password, true}
		}
	case b[1] != 0:
		return &Failure{Password, true} // it takes no one without one
	}
	ask := []byte{5, 1, 0}
	switch {
	case to.ip.Is4():
		ask = append(append(ask, 1), to.ip.AsSlice()...)
	case to.ip.Is6():
		ask = append(append(ask, 4), to.ip.AsSlice()...)
	default:
		ask = append(append(ask, 3, byte(len(to.host))), to.host...)
	}
	if _, err := conn.Write(binary.BigEndian.AppendUint16(ask, to.port)); err != nil {
		return err
	}
	if _, err := io.ReadFull(conn, b[:]); err != nil {
		return err
	}
	switch b[1] {
	case 0:
	case 2:
		return &Failure{Denied, true}
	case 1, 3, 4, 5, 6:
		return &Failure{Unreachable, false}
	default:
		return &Failure{Speech, true}
	}
	// The address it goes out from, of no use here.
	rest := map[byte]int{1: 4, 4: 16}[b[3]]
	if b[3] == 3 {
		if _, err := io.ReadFull(conn, b[:1]); err != nil {
			return err
		}
		rest = int(b[0])
	} else if rest == 0 {
		return &Failure{Speech, true}
	}
	_, err := io.CopyN(io.Discard, conn, int64(rest)+2)
	return err
}

// socks4 is SOCKS4, and for a name its extension 4a.
func (p Proxy) socks4(conn net.Conn, to target) error {
	ask := binary.BigEndian.AppendUint16([]byte{4, 1}, to.port)
	switch {
	case to.ip.Is4():
		ask = append(ask, to.ip.AsSlice()...)
	case to.ip.IsValid():
		return &Failure{Unreachable, false} // it knows no IPv6
	default:
		ask = append(ask, 0, 0, 0, 1)
	}
	ask = append(append(ask, p.User...), 0)
	if !to.ip.IsValid() {
		ask = append(append(ask, to.host...), 0)
	}
	if _, err := conn.Write(ask); err != nil {
		return err
	}
	var b [8]byte
	if _, err := io.ReadFull(conn, b[:]); err != nil {
		return err
	}
	switch {
	case b[0] != 0:
		return &Failure{Speech, true}
	case b[1] == 90:
		return nil
	case b[1] == 91:
		return &Failure{Unreachable, false}
	case b[1] == 92 || b[1] == 93:
		return &Failure{Password, true}
	}
	return &Failure{Speech, true}
}

// raceStep is how long one address may take before the next is tried too.
const raceStep = 300 * time.Millisecond

// dialAny connects to the first of ips that answers, trying them side by
// side when they take long.
func dialAny(ctx context.Context, ips []netip.Addr, port string) (net.Conn, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		conn net.Conn
		err  error
	}
	results := make(chan result) // taken by the loop, or closed by its sender
	next := time.NewTimer(0)
	defer next.Stop()
	first := error(failed(false, NoName))
	started, running := 0, 0
	for started < len(ips) || running > 0 {
		select {
		case <-next.C:
			if started == len(ips) {
				continue
			}
			to := net.JoinHostPort(ips[started].String(), port)
			started++
			running++
			go func() {
				conn, err := dialer().DialContext(ctx, "tcp", to)
				select {
				case results <- result{conn, err}:
				case <-ctx.Done():
					if conn != nil {
						conn.Close()
					}
				}
			}()
			next.Reset(raceStep)
		case r := <-results:
			if r.err == nil {
				return r.conn, nil
			}
			if running--; started-running == 1 {
				first = r.err
			}
			next.Reset(0)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, first
}
