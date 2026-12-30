package main

import (
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"keepin.my.id/desktop/cmd/keepin-mobile/phone"
	"keepin.my.id/desktop/internal/netroute"
	"keepin.my.id/desktop/internal/settings"
	kui "keepin.my.id/desktop/internal/ui"
)

// phoneProxy is the proxy of the network the phone is on, as its settings
// name it, asked for once until forget.
type phoneProxy struct {
	phone device
	turn  atomic.Int32
	known atomic.Pointer[knownProxy]
	mu    sync.Mutex // held while the phone is asked
}

type knownProxy struct {
	turn int32
	phone.Proxy
}

func (p *phoneProxy) get() phone.Proxy {
	if k := p.known.Load(); k != nil && k.turn == p.turn.Load() {
		return k.Proxy
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	turn := p.turn.Load()
	if k := p.known.Load(); k != nil && k.turn == turn {
		return k.Proxy
	}
	have, err := p.phone.Proxy()
	if err == nil && have.Host != "" && have.Port <= 0 {
		return have // Android has not run its setup script yet: asked again
	}
	if err != nil {
		log.Printf("keepin: proxy of the phone: %v", err)
		return phone.Proxy{} // asked again for the next request
	}
	p.known.Store(&knownProxy{turn, have})
	return have
}

// forget has the phone asked again: the network, or its settings, may be
// others.
func (p *phoneProxy) forget() {
	if p != nil {
		p.turn.Add(1)
	}
}

// of is the netroute.Route's System.
func (p *phoneProxy) of(req *http.Request) (*url.URL, error) {
	if u, err := http.ProxyFromEnvironment(req); u != nil || err != nil {
		return u, err
	}
	have := p.get()
	if have.Host == "" || netroute.Bypassed(strings.Split(have.Bypass, ","), req.URL) {
		return nil, nil
	}
	if have.Port <= 0 {
		return nil, netroute.ErrAddress // there is one, which cannot be asked yet
	}
	return &url.URL{Scheme: "http", Host: netroute.Proxy{Host: have.Host, Port: have.Port}.Address()}, nil
}

// follow puts the settings' way out in use, as Keepin opens.
func (a *app) follow() {
	if e, ok := a.engine.(interface{ Route() *netroute.Route }); ok {
		a.route = e.Route()
		a.route.Use(a.prefs.Peek().Network)
	}
}

// routeChanged goes on by the way just chosen: the connections and sessions
// of the one before are over, and what waited for a connection tries again.
func (a *app) routeChanged() {
	if e, ok := a.engine.(interface{ NetworkChanged() }); ok {
		e.NetworkChanged()
	}
	a.queue.NetworkBack()
	a.followUpdates()
}

func (a *app) networkSettings() {
	if a.route == nil {
		return
	}
	f := kui.NewNetworkForm(kui.NetworkHost{Route: a.route, Lang: lang, Changed: a.routeChanged, Post: a.onUI, Phone: true,
		Save: func(edit func(*netroute.Config)) (netroute.Config, error) {
			err := a.set(func(p *settings.Settings) { edit(&p.Network) })
			return a.prefs.Peek().Network, err
		}})
	a.network = f
	t := func(key string) string { return f.Text(key)() }
	group(t("network.title"), func() {
		choose(t("network.proxy"), f.Text("network.proxy.note"), func() {
			segments(t("network.proxy"), f.Modes(), f.ModeName, f.Mode.Get, f.SetMode)
		})
		ui.Show(f.Manual, func() { a.proxyFields(f) })
		rule()
		choose(t("network.ip"), f.Text("network.ip.note"), func() {
			segments(t("network.ip"), f.Versions(), f.VersionName, f.IP.Get, f.SetIP)
		})
		rule()
		press(t("network.dns"), func() string { return f.ResolverName(f.DNS.Get()) }, false, func() {
			a.pickOne(t("network.dns"), netroute.Resolvers(), f.ResolverName, f.DNS.Peek(), f.SetDNS)
		})
		ui.Text(f.Text("network.dns.note")).Style(mutedText(), s.PaddingBottom(12))
		ui.Show(f.CustomDNS, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(12), s.PaddingBottom(12)).Children(func() {
				networkField(f, "network.dns.url", "", f.DNSURL, f.UseDNS, func(in *ui.TextInputElement) {
					in.Keyboard(ui.KeyboardURL).Placeholder("https://dns.example/dns-query")
				})
				networkUse(f, "network.problem.dns", f.DNSUsed, "network.dns.use", f.UseDNS)
			})
		})
		ui.Show(func() bool { return f.Limits() != "" }, func() {
			ui.Text(f.Limits).Style(mutedText(), s.PaddingBottom(12))
		})
		rule()
		ui.Column().Style(s.Width(s.Fill), s.Padding(12, 0), s.Gap(8)).Children(func() {
			disabled(button("secondary", nil, t("network.test"), f.Test).Style(s.Width(s.Fill)), f.Testing.Get)
			ui.Show(f.Testing.Get, func() {
				intoSight(func() { ui.Text(t("network.testing")).Role(ui.RoleStatus).Style(mutedText()) })
			})
			ui.Show(func() bool { text, _ := f.Result(); return text != "" && !f.Testing.Get() }, func() {
				failed, _ := kui.StatusColors("error")
				intoSight(func() {
					ui.Text(func() string { text, _ := f.Result(); return text }).Role(ui.RoleStatus).
						Style(mutedText(), s.When(func() bool { text, ok := f.Result(); return text != "" && !ok }, s.Of(s.TextColor(failed))))
				})
			})
		})
	})
}

// proxyFields are the fields of the manual proxy.
func (a *app) proxyFields(f *kui.NetworkForm) {
	t := func(key string) string { return f.Text(key)() }
	ui.Column().Style(s.Width(s.Fill), s.Gap(12), s.PaddingBottom(12)).Role(ui.RoleGroup).Label(t("network.manual")).Children(func() {
		press(t("network.kind"), func() string { return kui.KindName(f.Kind.Get()) }, false, func() {
			a.pickOne(t("network.kind"), netroute.Kinds(), kui.KindName, f.Kind.Peek(), f.SetKind)
		})
		networkField(f, "network.address", "network.address.note", f.Address, f.UseProxy, func(in *ui.TextInputElement) {
			in.Keyboard(ui.KeyboardURL).Placeholder("127.0.0.1:8080")
		})
		networkField(f, "network.user", "", f.User, f.UseProxy, nil)
		ui.Show(f.HasPassword, func() {
			networkField(f, "network.password", "", f.Password, f.UseProxy, func(in *ui.TextInputElement) {
				in.Password(true).Placeholder(func() string {
					if f.KeepsPassword() {
						return t("network.password.kept")
					}
					return ""
				})
			})
		})
		networkField(f, "network.bypass", "network.bypass.note", f.Bypass, f.UseProxy, nil)
		button("ghost", nil, t("network.bypass.reset"), f.ResetBypass).Style(s.AlignSelf(s.Start), s.PaddingX(0))
		ui.Text(t("network.warning")).Style(mutedText())
		ui.Show(f.Session.Get, func() {
			color, _ := kui.StatusColors("warning")
			ui.Text(t("network.session")).Role(ui.RoleStatus).Style(mutedText(), s.TextColor(color))
		})
		networkUse(f, "network.problem.address", f.ProxyUsed, "network.use", f.UseProxy)
	})
}

// pickOne has the user choose one of values in the sheet.
func (a *app) pickOne(label string, values []string, name func(string) string, now string, pick func(string)) {
	a.sheet.show(label, func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(4, 10, 8, 10)).Children(func() { section(label) })
		ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Role(ui.RoleRadioGroup).Label(label).Children(func() {
			for _, v := range values {
				on := v == now
				ui.ButtonBase().Style(s.Width(s.Fill), s.MinHeight(52), s.Padding(8, 10), s.Gap(14), s.Radius(14), s.Align(s.Center), s.Justify(s.Start),
					s.Hover(s.Background(s.Palette.SurfaceHover)), s.Pressed(s.Background(s.Palette.SurfacePressed))).
					Role(ui.RoleRadio).Checked(on).Label(name(v)).OnClick(func() {
					a.sheet.close()
					pick(v)
				}).Children(func() {
					weight := s.Medium
					if on {
						weight = s.Semibold
					}
					ui.Text(name(v)).Style(font(sizeBody), s.FontWeight(weight), s.Grow(1), s.Shrink(1))
					if on {
						glyph(kui.IconCheck, 20)
					}
				})
			}
		})
	})
}

// networkField is a text field under its name, with a note, "" for none.
func networkField(f *kui.NetworkForm, label, note string, value *ui.Signal[string], use func(), more func(*ui.TextInputElement)) {
	var place ui.Element
	place = ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Focusable().FocusRing(false)
	place.Children(func() {
		name := ui.Text(f.Text(label)()).Style(font(14), s.FontWeight(s.Medium))
		in := ui.TextInputBase(value).Autocorrect(false).Capitalize(ui.CapitalizeNone).ReturnKey(ui.ReturnDone).OnChange(f.Typed).OnSubmit(func() {
			place.Focus() // the keyboard goes, which lies over what it says
			use()
		})
		if more != nil {
			more(in)
		}
		in.LabelledBy(name).Style(s.Width(s.Fill), s.Height(touch), s.PaddingX(14), s.Radius(14), s.Background(s.Palette.SurfaceHover), font(sizeBody))
		if note != "" {
			in.DescribedBy(ui.Text(f.Text(note)()).Style(mutedText()))
		}
	})
}

// networkUse says what is wrong with the fields above it, or whether they are
// in use, and puts them in use. problem names the group its problems are of:
// the resolver's own, or any of the proxy's.
func networkUse(f *kui.NetworkForm, problem string, used func() bool, label string, use func()) {
	wrong := func() string {
		if p := f.Problem.Get(); p != "" && (p == "network.problem.dns") == (problem == "network.problem.dns") {
			return p
		}
		return ""
	}
	red, _ := kui.StatusColors("error")
	ui.Show(func() bool { return wrong() != "" }, func() {
		ui.Text(func() string { return f.Text(wrong())() }).Role(ui.RoleAlert).Style(mutedText(), s.TextColor(red))
	}, func() {
		ui.Text(func() string {
			if used() {
				return f.Text("network.used")()
			}
			return f.Text("network.unused")()
		}).Role(ui.RoleStatus).Style(mutedText(), s.FontWeight(s.Medium))
	})
	ui.Show(func() bool { return !used() }, func() {
		button("primary", nil, f.Text(label)(), use).Style(s.Width(s.Fill))
	})
}
