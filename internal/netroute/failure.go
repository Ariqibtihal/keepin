package netroute

import (
	"context"
	"errors"
	"net"
	"syscall"

	"keepin.my.id/desktop/internal/apperr"
)

// Reason is why no connection came to be.
type Reason string

const (
	Refused     Reason = "refused"     // nothing listens there
	Timeout     Reason = "timeout"     // no answer in time
	NoName      Reason = "name"        // the name has no address
	Password    Reason = "password"    // the proxy wants another user or password
	Denied      Reason = "denied"      // the proxy does not serve this
	Unreachable Reason = "unreachable" // the site, or the proxy, is not reached
	Speech      Reason = "speech"      // it answers, but not as this kind of proxy
	Address     Reason = "address"     // the settings hold no usable address
	Resolver    Reason = "resolver"    // the chosen resolver does not answer
)

// Failure is a failure of the way out rather than of the site. Its text
// names no address.
type Failure struct {
	Reason Reason
	// Proxy tells that the proxy is what failed.
	Proxy bool
}

func (f *Failure) Error() string {
	if f.Proxy {
		return "the proxy failed: " + string(f.Reason)
	}
	return "no connection: " + string(f.Reason)
}

// failed is a Failure under the code the user is told of.
func failed(proxy bool, why Reason) error {
	code := apperr.Offline
	switch {
	case proxy:
		code = apperr.ProxyFailed
	case why == Resolver || why == NoName:
		code = apperr.NameFailed
	}
	f := &Failure{Reason: why, Proxy: proxy}
	return &apperr.Error{Code: code, Err: f}
}

// reasonOf reads why a connection failed.
func reasonOf(err error) Reason {
	var f *Failure
	var name *net.DNSError
	var timeout net.Error
	var errno syscall.Errno
	switch {
	case errors.As(err, &f):
		return f.Reason
	case errors.As(err, &name) && name.IsNotFound:
		return NoName
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		return Timeout
	case errors.Is(err, syscall.ECONNREFUSED), errors.As(err, &errno) && errno == 10061: // WSAECONNREFUSED
		return Refused
	}
	return Unreachable
}

// ofProxy reports whether err is a proxy's failure.
func ofProxy(err error) bool {
	var f *Failure
	return errors.As(err, &f) && f.Proxy
}
