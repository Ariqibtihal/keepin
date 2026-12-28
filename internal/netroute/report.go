package netroute

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// TestAddress answers with an empty page. It is a site Keepin asks anyway, so
// a test tells no one new of it.
const TestAddress = "https://www.youtube.com/generate_204"

const testWait = 10 * time.Second

// Report is how a test of the route went.
type Report struct {
	// Proxy tells that the way led through a proxy.
	Proxy bool
	Took  time.Duration
	// Reason is why no answer came, "" when one did, and AtProxy that the
	// proxy is what failed.
	Reason  Reason
	AtProxy bool
}

// Test makes one request to address over a new connection, as cfg says
// whether it is in use or not, and changes nothing.
func (r *Route) Test(ctx context.Context, cfg Config, address string) Report {
	ctx, cancel := context.WithTimeout(ctx, testWait)
	defer cancel()
	try := &Route{System: r.System, Secrets: r.Secrets}
	r.mu.Lock()
	try.typed = r.typed
	r.mu.Unlock()
	try.Use(cfg)
	defer try.Forget()
	u, err := url.Parse(address)
	if err != nil {
		return Report{Reason: Address}
	}
	start := time.Now()
	by, err := try.For(u)
	rep := Report{Proxy: by != nil || err != nil}
	if err == nil {
		tr := try.Transport(nil)
		defer tr.CloseIdleConnections()
		hc := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		var req *http.Request
		if req, err = http.NewRequestWithContext(ctx, http.MethodGet, address, nil); err == nil {
			var res *http.Response
			if res, err = hc.Do(req); err == nil {
				res.Body.Close()
			}
		}
	}
	rep.Took = time.Since(start)
	if err != nil {
		rep.Reason, rep.AtProxy = reasonOf(err), ofProxy(err)
	}
	return rep
}
