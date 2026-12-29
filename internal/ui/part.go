package ui

import (
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"keepin.my.id/desktop/internal/clip"
	"keepin.my.id/desktop/internal/i18n"
	"keepin.my.id/desktop/internal/planner"
)

const (
	// leastPart is the shortest part offered, and what the knobs keep
	// between them.
	leastPart = time.Second
	partKnob  = 20 // the width of a knob
)

// Part is the part of the video found that its download keeps, as both apps
// offer it below the formats. While it is off, the video is kept whole. It
// is made and used on the window's thread.
type Part struct {
	on *ui.Signal[bool]
	// from and to are the times as typed. An empty one is the start or the
	// end of the video.
	from, to *ui.Signal[string]
	// knobs are the last times that made sense, where the slider stands.
	knobs [2]*ui.Signal[time.Duration]
	// whole is the video's length, rounded up to a step so that its end is a
	// time one can type; 0 unknown.
	whole *ui.Signal[time.Duration]
}

// NewPart makes the choice, off.
func NewPart() *Part {
	return &Part{
		on: ui.NewSignal(false), from: ui.NewSignal(""), to: ui.NewSignal(""),
		knobs: [2]*ui.Signal[time.Duration]{ui.NewSignal(time.Duration(0)), ui.NewSignal(time.Duration(0))},
		whole: ui.NewSignal(time.Duration(0)),
	}
}

// Reset turns the choice off for a video of length whole, 0 for one that is
// not known. Its times are those the link named, or the whole video's.
func (p *Part) Reset(whole time.Duration, named clip.Range) {
	if step := stepOf(whole); whole%step != 0 {
		whole += step - whole%step
	}
	from, to := max(named.From, 0), named.To
	if whole > 0 {
		if from > whole-leastPart {
			from = 0
		}
		if to > whole {
			to = whole
		}
	}
	if to < from+leastPart {
		to = whole
	}
	p.on.Set(false)
	p.whole.Set(whole)
	p.set(0, from)
	p.set(1, to)
	if to == 0 {
		p.to.Set("")
	}
}

// Offered reports a video long enough to take a part of.
func (p *Part) Offered() bool {
	whole := p.whole.Get()
	return whole == 0 || whole >= 2*leastPart
}

// Range is the part to keep: the zero Range for the whole video. problem is
// the key of the text that tells why the times are no part, "" when they are.
func (p *Part) Range() (r clip.Range, problem string) {
	if !p.on.Get() || !p.Offered() {
		return clip.Range{}, ""
	}
	whole := p.whole.Get()
	to := whole
	var ok bool
	if text := p.from.Get(); strings.TrimSpace(text) != "" {
		if r.From, ok = clip.Parse(text); !ok {
			return clip.Range{}, "part.format"
		}
	}
	if text := p.to.Get(); strings.TrimSpace(text) != "" || whole == 0 {
		if to, ok = clip.Parse(text); !ok {
			return clip.Range{}, "part.format"
		}
	}
	if whole > 0 {
		// The length is often told in whole seconds.
		if to > whole && to <= whole+time.Second {
			to = whole
		}
		if to > whole || r.From >= whole {
			return clip.Range{}, "part.past"
		}
	}
	if to < r.From+leastPart {
		return clip.Range{}, "part.order"
	}
	if r.To = to; whole > 0 && r.From == 0 && r.To == whole {
		return clip.Range{}, ""
	}
	return r, ""
}

// Problem is what is wrong with the times in language l, "" for nothing.
func (p *Part) Problem(l i18n.Lang) string {
	_, key := p.Range()
	switch key {
	case "":
		return ""
	case "part.past":
		return i18n.F(l, key, clip.Clock(p.whole.Get()))
	}
	return i18n.T(l, key)
}

// Size estimates the size of the part of a file of size bytes, 0 when it
// cannot be told.
func (p *Part) Size(size int64) int64 {
	r, problem := p.Range()
	whole := p.whole.Get()
	if problem != "" || size <= 0 || !r.Set() || whole <= 0 {
		return 0
	}
	return max(int64(float64(size)*(r.Length().Seconds()/whole.Seconds())), 1)
}

// Of is o with the size of the part in place of the whole file's, an estimate,
// where one is chosen.
func (p *Part) Of(o planner.Option) planner.Option {
	if size := p.Size(o.Size); size > 0 {
		o.Size, o.SizeEstimated = size, true
	}
	return o
}

// set puts end k, 0 the start and 1 the end, at d.
func (p *Part) set(k int, d time.Duration) {
	p.knobs[k].Set(d)
	text := p.from
	if k == 1 {
		text = p.to
	}
	text.Set(clip.Clock(d))
}

// typed moves the knobs to the times typed, once they are a part.
func (p *Part) typed() {
	r, problem := p.Range()
	if problem != "" {
		return
	}
	if !r.Set() {
		r.To = p.whole.Peek()
	}
	p.knobs[0].Set(r.From)
	p.knobs[1].Set(r.To)
}

// tidy writes a time as a clock once its field is left: 80 as 1:20.
func (p *Part) tidy(k int) {
	text := p.from
	if k == 1 {
		text = p.to
	}
	switch d, ok := clip.Parse(text.Peek()); {
	case ok:
		text.Set(clip.Clock(d))
	case strings.TrimSpace(text.Peek()) != "":
	case k == 0:
		text.Set(clip.Clock(0))
	case p.whole.Peek() > 0:
		text.Set(clip.Clock(p.whole.Peek()))
	}
}

// step is how far a key moves a knob, and what a drag snaps to.
func (p *Part) step() time.Duration { return stepOf(p.whole.Peek()) }

func stepOf(whole time.Duration) time.Duration {
	if whole < 30*time.Second {
		return 100 * time.Millisecond
	}
	return time.Second
}

// move puts knob k at d, no nearer to the other than the shortest part.
func (p *Part) move(k int, d time.Duration) {
	whole, step := p.whole.Peek(), p.step()
	d = d.Round(step)
	if k == 0 {
		d = max(min(d, p.knobs[1].Peek()-leastPart), 0)
	} else {
		d = min(max(d, p.knobs[0].Peek()+leastPart), whole)
	}
	// Both, since a time typed wrong would hold the other back.
	p.set(k, d)
	p.set(1-k, p.knobs[1-k].Peek())
}

// PartLook is how an app shows the choice.
type PartLook struct {
	Body, Meta s.Attr
	Height     float32 // of the fields and the slider
	Touch      bool    // fingers use it, inside a page that scrolls
}

// View shows the choice for the format opt tells of, in the language lang
// tells: a switch, and once it is on the two times, a slider between them,
// how long and large the part is, and what is downloaded for it.
func (p *Part) View(look PartLook, lang func() i18n.Lang, opt func() (planner.Option, bool)) {
	t := func(key string) func() string { return func() string { return i18n.T(lang(), key) } }
	ui.Show(p.Offered, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Role(ui.RoleGroup).Label(t("part.title")).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.MinHeight(look.Height), s.Gap(16), s.Align(s.Center)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Shrink(1), s.Basis(0), s.Gap(2)).Children(func() {
					ui.Text(t("part.title")).Style(look.Body, s.FontWeight(s.Medium))
					ui.Text(t("part.hint")).Style(look.Meta)
				})
				ui.Switch(p.on, "").Label(t("part.title"))
			})
			ui.Show(p.on.Get, func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.End)).Children(func() {
					p.field(look, 0, p.from, t("part.from"))
					p.field(look, 1, p.to, t("part.to"))
				})
				ui.Show(func() bool { return p.whole.Get() > 0 }, func() { p.slider(look, t) })
				ui.Show(func() bool { _, problem := p.Range(); return problem != "" }, func() {
					ui.Text(func() string { return p.Problem(lang()) }).Style(look.Meta, s.TextColor(errorFg)).Role(ui.RoleAlert)
				}, func() {
					ui.Text(func() string { return p.about(lang(), opt) }).Style(look.Meta, s.TextColor(s.Palette.Text), s.FontFeatures("tnum"))
					ui.Text(func() string {
						if o, ok := opt(); ok && !o.Ranged() {
							return i18n.T(lang(), "part.whole")
						}
						return i18n.T(lang(), "part.only")
					}).Style(look.Meta)
				})
			})
		})
	})
}

// about tells how long the part is, and about how large.
func (p *Part) about(l i18n.Lang, opt func() (planner.Option, bool)) string {
	r, _ := p.Range()
	length := r.Length()
	if !r.Set() {
		length = p.whole.Get()
	}
	parts := []string{i18n.F(l, "part.length", clip.Clock(length))}
	if o, ok := opt(); ok {
		if size := p.Size(o.Size); size > 0 {
			parts = append(parts, "≈"+i18n.Size(l, size))
		}
	}
	return join(parts)
}

func (p *Part) field(look PartLook, k int, text *ui.Signal[string], label func() string) {
	wrong := func() bool {
		v := text.Get()
		_, ok := clip.Parse(v)
		return !ok && strings.TrimSpace(v) != ""
	}
	var place ui.Element
	place = ui.Column().Style(s.Grow(1), s.Shrink(1), s.Basis(0), s.Gap(4), s.MaxWidth(180))
	if look.Touch {
		place.Focusable().FocusRing(false)
	}
	place.Children(func() {
		ui.Text(label).Style(look.Meta).AccessHidden(true)
		focused := ui.NewSignal(false)
		in := ui.TextInputBase(text).Autocorrect(false).Capitalize(ui.CapitalizeNone).ReturnKey(ui.ReturnDone).MaxLength(16).
			OnChange(p.typed).OnSubmit(func() {
			p.tidy(k)
			if look.Touch {
				place.Focus() // the keyboard goes, which lies over what comes next
			}
		})
		if look.Touch {
			// Digits and a point: 1.20 reads as 1:20 does.
			in.Keyboard(ui.KeyboardDecimal)
		}
		in.Label(label).Invalid(wrong).
			OnFocus(func(on bool) {
				if focused.Set(on); !on {
					p.tidy(k)
				}
			}).
			Style(look.Body, s.Width(s.Fill), s.Height(look.Height), s.PaddingX(14), s.Radius(min(look.Height/2, 18)), s.BorderWidth(1),
				s.BorderColor(controlEdge), s.Background(s.Palette.Surface), s.FontFeatures("tnum"),
				s.When(focused.Get, s.Of(s.BorderColor(s.Palette.Text), s.BorderWidth(2))),
				s.When(wrong, s.BorderColor(errorFg)))
	})
}

// slider is the video's length with a knob at each end of the part.
func (p *Part) slider(look PartLook, t func(string) func() string) {
	whole := p.whole.Get()
	at := func(k int) float32 {
		return min(max(float32(p.knobs[k].Get().Seconds()/whole.Seconds()), 0), 1)
	}
	box := ui.Box().Style(s.Width(s.Fill), s.Height(look.Height), s.NoShrink(true), s.Cursor(s.CursorPointer)).
		Role(ui.RoleGroup).Label(t("part.slider"))
	var knobs [2]ui.Element
	held := -1
	putBack := func() {}
	// Heard on the knobs as well, which keep a press on them to themselves.
	drag := func(ev ui.PointerEvent) {
		switch {
		case ev.Kind == ui.PointerCancel && held >= 0:
			// The page took the finger to scroll: it chose no time.
			held = -1
			putBack()
			return
		case ev.Kind == ui.PointerRelease || ev.Kind == ui.PointerCancel:
			held = -1
			return
		case ev.Button != 0:
			return
		}
		line := box.Bounds()
		room := line.W - partKnob
		if room <= 0 {
			return
		}
		d := time.Duration(float64(min(max((ev.Window.X-line.X-partKnob/2)/room, 0), 1)) * float64(whole))
		if ev.Kind == ui.PointerPress {
			// The nearer knob, or past both the one on that side.
			held = 0
			from, to := p.knobs[0].Peek(), p.knobs[1].Peek()
			if d >= to || math.Abs((d-to).Seconds()) < math.Abs((d-from).Seconds()) {
				held = 1
			}
			knobs[held].Focus()
			texts := [2]string{p.from.Peek(), p.to.Peek()}
			putBack = func() {
				p.knobs[0].Set(from)
				p.knobs[1].Set(to)
				p.from.Set(texts[0])
				p.to.Set(texts[1])
			}
		}
		if held >= 0 {
			p.move(held, d)
		}
	}
	box.OnPointer(drag)
	if look.Touch {
		box.DragAxis(s.Horizontal)
	}
	box.Draw(func(pt *ui.Painter, r ui.Rect) {
		const thick = 4
		x := func(k int) float32 {
			return r.X + partKnob/2 + (r.W-partKnob)*min(max(float32(p.knobs[k].Peek().Seconds()/whole.Seconds()), 0), 1)
		}
		y := r.Y + r.H/2
		pt.Fill(ui.Rect{X: r.X, Y: y - thick/2, W: r.W, H: thick}, trackColor()(), thick/2)
		pt.Fill(ui.Rect{X: x(0), Y: y - thick/2, W: x(1) - x(0), H: thick}, s.Palette.Accent, thick/2)
	})
	ui.Effect(func() { p.knobs[0].Get(); p.knobs[1].Get(); box.Repaint() })
	box.Children(func() {
		ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Right(partKnob), s.Top(0), s.Height(look.Height)).Children(func() {
			for k, name := range [2]string{"part.from", "part.to"} {
				knobs[k] = ui.Box().Style(s.Position(s.Absolute), s.Top((look.Height-partKnob)/2), s.Width(partKnob), s.Height(partKnob),
					s.Radius(partKnob/2), s.Background(s.Palette.Accent), s.BorderWidth(3), s.BorderColor(s.Palette.Surface),
					s.Dynamic(func() s.Attr { return s.Left(s.Percent(at(k) * 100)) })).
					Focusable().Role(ui.RoleSlider).Orientation(ui.Horizontal).Label(t(name)).
					Range(0, whole.Seconds(), func() float64 { return p.knobs[k].Get().Seconds() }).Step(p.step().Seconds()).
					Value(func() string { return clip.Clock(p.knobs[k].Get()) }).
					OnKey(func(e ui.KeyEvent) bool { return p.key(k, e) }).OnPointer(drag)
				if look.Touch {
					knobs[k].DragAxis(s.Horizontal)
				}
			}
		})
	})
}

// key moves knob k as the keys of a slider do.
func (p *Part) key(k int, e ui.KeyEvent) bool {
	if e.Mods != 0 {
		return false
	}
	now, step := p.knobs[k].Peek(), p.step()
	switch e.Key {
	case ui.KeyLeft, ui.KeyDown:
		now -= step
	case ui.KeyRight, ui.KeyUp:
		now += step
	case ui.KeyPageDown:
		now -= 10 * step
	case ui.KeyPageUp:
		now += 10 * step
	case ui.KeyHome:
		now = 0
	case ui.KeyEnd:
		now = p.whole.Peek()
	default:
		return false
	}
	p.move(k, now)
	return true
}
