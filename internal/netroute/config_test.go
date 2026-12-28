package netroute

import (
	"encoding/json"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestParseProxy(t *testing.T) {
	old := Proxy{Kind: SOCKS5, Host: "old", Port: 1, User: "me", Password: "pw"}
	for _, c := range []struct {
		text string
		want Proxy
	}{
		{"127.0.0.1:8080", Proxy{SOCKS5, "127.0.0.1", 8080, "me", "pw"}}, // the rest stays
		{" proxy.example.com:3128 ", Proxy{SOCKS5, "proxy.example.com", 3128, "me", "pw"}},
		{"[::1]:1080", Proxy{SOCKS5, "::1", 1080, "me", "pw"}},
		{"http://h:80", Proxy{Kind: HTTP, Host: "h", Port: 80}},
		{"HTTPS://u:p@h:443/", Proxy{HTTPS, "h", 443, "u", "p"}},
		{"socks5h://u:p%40ss@h:1080", Proxy{SOCKS5, "h", 1080, "u", "p@ss"}},
		{"socks://h:1080", Proxy{Kind: SOCKS5, Host: "h", Port: 1080}},
		{"socks4a://id@h:1080", Proxy{SOCKS4a, "h", 1080, "id", ""}},
		{"http://u:100%@a:b@h:8080", Proxy{HTTP, "h", 8080, "u", "100%@a:b"}}, // pasted as it is
	} {
		if got, err := ParseProxy(c.text, old); err != nil || got != c.want {
			t.Errorf("%q: %+v, %v; want %+v", c.text, got, err, c.want)
		}
	}
	for _, bad := range []string{"", "h", "h:", ":80", "h:0", "h:70000", "h:x", "ftp://h:21", "http://h", "a b:80", "h/x:80", "a:b:80", "http://"} {
		if got, err := ParseProxy(bad, old); err == nil || got.Host != "" && got.Host != old.Host && got.valid() {
			t.Errorf("%q was read as %+v", bad, got)
		}
	}
	if p, _ := ParseProxy("h:80", Proxy{}); p.Kind != HTTP {
		t.Errorf("a bare address is of kind %q", p.Kind)
	}
}

func TestParseResolver(t *testing.T) {
	for text, want := range map[string]string{
		"https://dns.example.com/dns-query":   "https://dns.example.com/dns-query",
		" https://dns.example.com/abc{?dns} ": "https://dns.example.com/abc",
		"http://dns.example.com/dns-query":    "",
		"dns.example.com":                     "",
		"https://user:pw@dns.example.com/":    "",
		"https:///dns-query":                  "",
	} {
		if got, err := ParseResolver(text); got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q, %v", text, got, err)
		}
	}
}

func TestBypass(t *testing.T) {
	list, err := ParseBypass("<local>, *.Example.com;.corp.test\n10.0.0.0/8 192.168.1.7 host.test:8443 [fd00::1]:443 fc00::/7 a*b*c.test Dotted.test.")
	if err != nil || len(list) != 10 {
		t.Fatalf("%q, %v", list, err)
	}
	b := newBypass(list)
	for at, want := range map[string]bool{
		"https://printer/":           true,
		"https://www.example.com/":   true,
		"https://example.com/":       false,
		"https://notexample.com/":    false,
		"https://x.corp.test/":       true,
		"https://10.2.3.4/":          true,
		"https://[::ffff:10.2.3.4]/": true,
		"https://11.2.3.4/":          false,
		"https://192.168.1.7:81/":    true,
		"https://host.test:8443/":    true,
		"https://host.test/":         false,
		"https://[fd00::1]/":         true,
		"https://[2001:db8::1]/":     false,
		"https://aXXbYYc.test/":      true,
		"https://aXXc.test/":         false,
		"https://WWW.EXAMPLE.COM./":  true,
		"https://10.example.org/":    false,
		"https://dotted.test/":       true,
	} {
		u, _ := url.Parse(at)
		if got := b.has(u); got != want {
			t.Errorf("%s: direct %v, want %v", at, got, want)
		}
	}
	for _, bad := range []string{"10.0.0.0/99", "http://x.test", "a@b", "<remote>", "x/y"} {
		if _, err := ParseBypass(bad); err == nil {
			t.Errorf("%q is taken", bad)
		}
	}
	if list, err := ParseBypass(" "); err != nil || list == nil || len(list) != 0 {
		t.Errorf("an emptied list is %#v, %v", list, err)
	}
	for _, u := range []string{"https://192.168.0.1/", "https://172.31.0.1/", "https://nas/"} {
		u, _ := url.Parse(u)
		if !newBypass(Config{}.Direct()).has(u) {
			t.Errorf("%s goes through the proxy by default", u)
		}
	}
}

// The password is never written, an emptied bypass list stays empty, and a
// choice of a newer Keepin's does as the system does.
func TestConfigFile(t *testing.T) {
	in := Config{Mode: Manual, Proxy: Proxy{SOCKS5, "h", 1080, "u", "hunter2"}, Bypass: []string{}, IP: IPv4, DNS: CustomDNS, DNSURL: "https://d.test/q"}
	b, err := json.Marshal(in)
	if err != nil || strings.Contains(string(b), "hunter2") {
		t.Fatalf("%s, %v", b, err)
	}
	var out Config
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	in.Proxy.Password = ""
	if !reflect.DeepEqual(out, in) || out.Bypass == nil {
		t.Errorf("%+v, want %+v", out, in)
	}
	if b, _ := json.Marshal(Config{}); string(b) != "{}" {
		t.Errorf("the defaults are written as %s", b)
	}
	odd := Config{Mode: "tor", IP: "ipv8", DNS: "dnssec", Proxy: Proxy{Kind: "gopher"}}.Normalize()
	if !reflect.DeepEqual(odd, Config{}) {
		t.Errorf("%+v", odd)
	}
	// Never off the way the user chose, even when it cannot work.
	if c := (Config{Mode: Manual, DNS: CustomDNS}).Normalize(); c.Mode != Manual || c.DNS != CustomDNS {
		t.Errorf("%+v", c)
	}
}
