package ui

import (
	"image"
	"image/color"
	"log"
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"keepin.my.id/desktop/internal/pictures"
	"keepin.my.id/desktop/internal/settings"
)

// What shows behind the pages (Settings > Appearance > Background): a glow, a
// fade or waves in the colors of the theme, or a picture of the user's own. It
// is drawn once into a bitmap, off the window's thread, so that a frame only
// puts that down. Texts lie on it, so each of its pixels gives way to the
// theme's background as far as they need to be read (legible).

// PictureSide is the longer side of the picture kept, of which a part may show.
const PictureSide = 2048

// BackdropSide is the longer side of the bitmap, in pixels: enough for a photo
// that others are read on.
const BackdropSide = 1280

// BackdropOptions tell the layer what to draw. Kind and Tint are followed;
// Picture returns the user's picture as a file has it, off the window's
// thread, and Version changes with it.
type BackdropOptions struct {
	Kind    func() settings.Backdrop
	Tint    func(dark bool) string
	Picture func() []byte
	Version func() int
	// Rest has one that moves stand still for a while; nil never does.
	Rest func() bool
	// Stir tells it of what the user does; without one it moves on and on.
	Stir *Stirrer
	// Within has it fill what it is in, as a preview, not the window.
	Within bool
}

// drawnFor is what a bitmap was drawn for.
type drawnFor struct {
	settings.Backdrop
	tint       string
	dark, tall bool
	version    int
	// turn is how far a moving one has gone round, from 0 to 1: that of a still
	// one is 0.
	turn float64
	// ratio is how many times as wide as high the window is, which a picture is
	// cut to; 0 leaves it whole.
	ratio float64
}

// colors are those of w's theme, and the index of its mode in them.
func (w drawnFor) colors() (c colors, i int) {
	if w.dark {
		i = 1
	}
	return colorsOf(w.tint), i
}

// BackdropLayer lies behind what comes after it in a stack. It takes no press,
// and a screen reader passes it by.
func BackdropLayer(o BackdropOptions) {
	c := ui.Current()
	drawn, moves := ui.NewSignal[*ui.Bitmap](nil), ui.NewSignal[*moving](nil)
	show := func(still *ui.Bitmap, m *moving) {
		drawn.Set(still)
		moves.Set(m)
	}
	want := ui.NewMemo(func() drawnFor {
		b := o.Kind()
		if b.Kind == settings.BackdropNone {
			return drawnFor{}
		}
		b.Speed, b.Always = 0, false // not drawn
		size, dark := c.Size().Get(), c.Theme().Dark
		w := drawnFor{Backdrop: b, tint: o.Tint(dark), dark: dark, version: o.Version()}
		if b.Kind != settings.BackdropPicture {
			w.Blur, w.version, w.tall = 0, 0, size.Height > size.Width
			w.X, w.Y, w.Zoom = 0, 0, 0
			if b.Kind != settings.BackdropWaves {
				w.Often = 0
			}
		} else if w.Mix = ""; size.Width > 0 && size.Height > 0 {
			w.ratio = math.Round(float64(size.Width/size.Height)*20) / 20 // not anew for each step of a window made larger
		}
		return w
	})
	var last drawnFor
	turn := 0
	var gone time.Duration // how far it has moved, also as it is drawn anew
	ui.Effect(func() {
		w := want.Get()
		turn++
		now := turn
		if w.Kind == settings.BackdropNone || w.tint != last.tint || w.dark != last.dark {
			show(nil, nil) // that of other colors would hide the texts
		}
		if last = w; w.Kind == settings.BackdropNone {
			return
		}
		go func() {
			var own image.Image
			if w.Kind == settings.BackdropPicture {
				var err error
				if own, err = pictures.Decode(o.Picture()); err != nil {
					log.Printf("keepin: background picture: %v", err)
					return
				}
			}
			var still *ui.Bitmap
			var m *moving
			if w.Moves {
				m = drawMoving(w, own)
			} else {
				still = ui.NewBitmap(drawBackdrop(w, own))
			}
			c.Post(func() {
				if now == turn {
					show(still, m)
				}
			})
		}()
	})
	ui.OnCleanup(func() { turn++ })
	ui.Show(func() bool { return drawn.Get() != nil }, func() {
		ui.Image(func() ui.ImageSource { return drawn.Get() }).Fit(ui.Cover).
			Style(o.place()).PassThrough(true).AccessHidden(true)
	})
	ui.DynamicOn(moves.Get, func(m *moving) {
		if m != nil {
			moveLayer(m, o, &gone)
		}
	})
}

// place is that of the layer: the whole page, and past its sides, where a phone
// on its side has a camera or its own bar.
func (o BackdropOptions) place() s.Attr {
	if o.Within {
		return s.Of(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0))
	}
	safe := ui.Current().SafeArea()
	return s.Dynamic(func() s.Attr {
		in := safe.Get()
		return s.Of(s.Position(s.Absolute), s.Left(-in.Left), s.Right(-in.Right), s.Top(0), s.Height(s.Fill))
	})
}

// KeepBackdrop makes a picture the user chose into what is kept of it.
func KeepBackdrop(data []byte) ([]byte, error) {
	img, err := pictures.DecodeUpright(data)
	if err != nil {
		return nil, err
	}
	return pictures.Encode(pictures.Blurred(pictures.Fit(img, PictureSide), 0)), nil
}

// drawBackdrop draws w, own being the user's picture.
func drawBackdrop(w drawnFor, own image.Image) *image.RGBA {
	defer pictures.GiveBackSoon()
	c, i := w.colors()
	var out *image.RGBA
	clear := float64(w.Clear) / 100
	if w.Kind == settings.BackdropPicture {
		b := own.Bounds()
		img := pictures.Fit(cropped(own, cropOf(b.Dx(), b.Dy(), w.ratio, w.Backdrop)), BackdropSide)
		side := float64(max(img.Bounds().Dx(), img.Bounds().Dy()))
		radius := float64(w.Blur) / 100 * 48 * side / BackdropSide
		if radius > 12 { // nothing small is left to see
			img = pictures.Fit(img, int(side/2))
			radius /= 2
		}
		out = pictures.Blurred(img, int(math.Round(radius)))
		tone(out, c, i)
		faded(out, rgbOf(c.background[i]), clear)
		return out
	} else {
		width, height := 900, 600
		if w.tall {
			width, height = 480, 960
		}
		if w.Moves { // one of many, and nothing in it is small
			width, height = width/3, height/3
		}
		out = image.NewRGBA(image.Rect(0, 0, width, height))
		pattern(out, w.Kind, w.paints(), shapeOf(w.Backdrop), w.turn)
	}
	legible(out, c, i, clear)
	return out
}

type rgb [3]float64

func rgbOf(hex string) rgb {
	c := s.Hex(hex)
	return rgb{float64(c.R), float64(c.G), float64(c.B)}
}

func (a rgb) mix(b rgb, t float64) rgb {
	for i := range a {
		a[i] += (b[i] - a[i]) * t
	}
	return a
}

// paints are the colors a pattern is drawn in: what it stands on, the theme's own
// and one beside it.
type paints struct{ bg, own, other rgb }

// paints are those of w: beside the theme's color that of the tint mixed in, or
// one a few steps round the color wheel.
func (w drawnFor) paints() paints {
	c := colorsOf(w.tint)
	i := 0
	if w.dark {
		i = 1
	}
	var mix *rgb
	if w.Mix != "" {
		m := rgbOf(colorsOf(w.Mix).primary[i])
		mix = &m
	}
	return paintsOf(rgbOf(c.background[i]), rgbOf(c.primary[i]), mix, w.dark)
}

func paintsOf(bg, main rgb, mix *rgb, dark bool) paints {
	p := paints{bg: bg, own: deep(main, dark, 0), other: deep(main, dark, 38)}
	if mix != nil {
		p.other = deep(*mix, dark, 0)
	}
	return p
}

// deep is a color of the hue of c, turned, that a background shows as strongly as
// the texts on it allow: full, and as dark or light as they need it. The theme's
// main colors are made to stand out from the background, and next to nothing of
// them was left once texts could be read on them.
func deep(c rgb, dark bool, turn float64) rgb {
	_, a, b := pictures.OKLab(c[0]/255, c[1]/255, c[2]/255)
	chroma, hue := math.Hypot(a, b), math.Atan2(b, a)*180/math.Pi+turn
	if chroma < 0.02 { // a gray: a breath of warmth
		chroma, hue = 0.025, 70+turn
	}
	if dark {
		return rgbOf(oklch(0.40, min(chroma*1.7, 0.19), hue))
	}
	return rgbOf(oklch(0.86, min(chroma*1.1, 0.12), hue))
}

// waveOf are the colors of wave n: at its crest, where light falls on it, and
// further down.
func (p paints) waveOf(n int) (lit, base rgb) {
	far := float64(n) / (waveCount - 1)
	base = p.bg.mix(p.own.mix(p.other, far), 0.38+0.62*far)
	return base.mix(p.other.mix(p.own, far), 0.35).mix(rgb{255, 255, 255}, 0.05), base
}

// waveLight is how far down light reaches in a wave, of the height.
const waveLight = 0.11

// pattern draws a kind in p, as it is after turn of its way round.
func pattern(out *image.RGBA, kind string, p paints, v shape, turn float64) {
	w, h := float64(out.Rect.Dx()), float64(out.Rect.Dy())
	side := math.Max(w, h)
	glow := func(x, y, cx, cy, r float64) float64 {
		d := math.Hypot(x-cx*w, y-cy*h) / (r * side)
		return math.Exp(-d * d * 2.5)
	}
	// sway is where something is on its way, from where it is at rest.
	sway := func(far, at float64) float64 {
		return far * v.force * (math.Sin(2*math.Pi*(turn+at)) - math.Sin(2*math.Pi*at))
	}
	ax, ay := 0.05+sway(0.13, 0.05), 0.02+sway(0.09, 0.3)
	bx, by := 1+sway(0.12, 0.55), 0.45+sway(0.15, 0.1)
	cx, cy := 0.2+sway(0.17, 0.8), 1.05+sway(0.08, 0.45)
	slope := 0.35 + sway(0.45, 0)
	between := p.own.mix(p.other, 0.5)
	type shades struct{ lit, base rgb }
	var waves [waveCount]shades
	for n := range waves {
		waves[n].lit, waves[n].base = p.waveOf(n)
	}
	for y := range out.Rect.Dy() {
		fy := float64(y)
		for x := range out.Rect.Dx() {
			fx := float64(x)
			c := p.bg
			switch kind {
			case settings.BackdropGlow:
				one, two, three := glow(fx, fy, ax, ay, 0.46), 0.9*glow(fx, fy, bx, by, 0.40), 0.9*glow(fx, fy, cx, cy, 0.44)
				all := one + two + three
				for i := range c {
					c[i] = (p.own[i]*one + p.other[i]*two + between[i]*three) / all
				}
				c = p.bg.mix(c, 1-math.Exp(-1.9*all))
			case settings.BackdropFade:
				// Counted from the side it falls away from, so that it begins at 0.
				t := (fy/h + fx/w*slope - min(slope, 0)) / (1 + math.Abs(slope))
				const half = 0.55
				if c = c.mix(p.own, math.Pow(min(t/half, 1), 1.3)); t > half {
					c = c.mix(p.other, (t-half)/(1-half))
				}
			case settings.BackdropWaves:
				for n, wave := range waves {
					k := float64(n)
					top := h*waveTop(n) + h*waveRise*v.force*math.Sin(fx/w*(3.2+0.7*k)*v.often+k*1.9)
					if fy > top-0.5 {
						// One pixel wide, so that the edge is not a stair.
						c = c.mix(wave.lit.mix(wave.base, min((fy-top)/(waveLight*h), 1)), min(fy-top+0.5, 1))
					}
				}
			}
			// Wide fades of near colors show bands without a little noise.
			noise := float64((x*13+y*7+x*y*3)%16)/16 - 0.5
			out.SetRGBA(x, y, color.RGBA{level(c[0] + noise), level(c[1] + noise), level(c[2] + noise), 255})
		}
	}
}

func level(v float64) uint8 { return uint8(min(max(math.Round(v), 0), 255)) }

// readContrast is what the texts have on a backdrop: that of WCAG AA for small
// ones, and a little for the rounding of its pixels.
const readContrast = 4.5 * 1.02

// brightness bounds the relative luminance of what the texts of a theme are
// read on: from lo to hi.
func (c colors) brightness(i int) (lo, hi float64) {
	hi = 1
	for _, fg := range [][2]string{c.text, c.muted, colError} {
		l := rgbOf(fg[i]).luminance()
		if i == 0 {
			lo = math.Max(lo, readContrast*(l+0.05)-0.05)
		} else {
			hi = math.Min(hi, (l+0.05)/readContrast-0.05)
		}
	}
	return lo, hi
}

func (a rgb) luminance() float64 {
	lin := func(v float64) float64 {
		if v /= 255; v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(a[0]) + 0.7152*lin(a[1]) + 0.0722*lin(a[2])
}

// legible blends every pixel into the theme's background: all but clear of it,
// and where the texts could not be read as much more as they need.
func legible(img *image.RGBA, c colors, i int, clear float64) {
	bg := rgbOf(c.background[i])
	lo, hi := c.brightness(i)
	fits := func(p rgb) bool {
		l := p.luminance()
		return l >= lo && l <= hi
	}
	// Near colors share their answer, one more than which is known of them; a
	// photo has a few thousand.
	const step, steps = 4, 64
	known := make([]float32, steps*steps*steps)
	share := func(r, g, b uint8) float64 {
		p := [3]int{int(r) / step, int(g) / step, int(b) / step}
		at := &known[(p[0]*steps+p[1])*steps+p[2]]
		if *at > 0 {
			return float64(*at) - 1
		}
		t := clear
		// The darkest and the brightest of what shares it are enough: each channel
		// has the luminance grow.
		for _, d := range []float64{0, step - 1} {
			px := rgb{float64(p[0])*step + d, float64(p[1])*step + d, float64(p[2])*step + d}
			if fits(bg.mix(px, t)) {
				continue
			}
			from, to := 0.0, t
			for range 8 {
				if half := (from + to) / 2; fits(bg.mix(px, half)) {
					from = half
				} else {
					to = half
				}
			}
			t = from
		}
		*at = float32(t) + 1
		return t
	}
	for k := 0; k+3 < len(img.Pix); k += 4 {
		p := img.Pix[k : k+4 : k+4]
		t := share(p[0], p[1], p[2])
		m := bg.mix(rgb{float64(p[0]), float64(p[1]), float64(p[2])}, t)
		p[0], p[1], p[2], p[3] = level(m[0]), level(m[1]), level(m[2]), 255
	}
}
