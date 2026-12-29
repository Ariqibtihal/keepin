package ui

import (
	"image"
	"image/color"
	"log"
	"math"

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
}

// colors are those of w's theme, the index of its mode in them, and from which
// to which a pattern goes.
func (w drawnFor) colors() (c colors, i int, bg, main rgb) {
	if w.dark {
		i = 1
	}
	c = colorsOf(w.tint)
	return c, i, rgbOf(c.background[i]), rgbOf(c.primary[i])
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
		size, dark := c.Size().Get(), c.Theme().Dark
		w := drawnFor{Backdrop: b, tint: o.Tint(dark), dark: dark, version: o.Version()}
		if b.Kind != settings.BackdropPicture {
			w.Blur, w.version, w.tall = 0, 0, size.Height > size.Width
		}
		return w
	})
	var last drawnFor
	turn := 0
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
			Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(s.Fill), s.Height(s.Fill)).PassThrough(true).AccessHidden(true)
	})
	ui.DynamicOn(moves.Get, func(m *moving) {
		if m != nil {
			moveLayer(m, o.Rest, o.Stir)
		}
	})
}

// KeepBackdrop makes a picture the user chose into what is kept of it.
func KeepBackdrop(data []byte) ([]byte, error) {
	img, err := pictures.DecodeUpright(data)
	if err != nil {
		return nil, err
	}
	return pictures.Encode(pictures.Blurred(pictures.Fit(img, BackdropSide), 0)), nil
}

// drawBackdrop draws w, own being the user's picture.
func drawBackdrop(w drawnFor, own image.Image) *image.RGBA {
	c, i, bg, main := w.colors()
	var out *image.RGBA
	clear := float64(w.Clear) / 100
	if w.Kind == settings.BackdropPicture {
		img := own
		radius := float64(w.Blur) / 100 * 48
		if radius > 12 { // nothing small is left to see
			img = pictures.Fit(img, BackdropSide/2)
			radius /= 2
		}
		out = pictures.Blurred(img, int(math.Round(radius)))
		clear = 0.2 + 0.8*clear
	} else {
		width, height := 900, 600
		if w.tall {
			width, height = 480, 960
		}
		if w.Moves { // one of many, and nothing in it is small
			width, height = width/3, height/3
		}
		out = image.NewRGBA(image.Rect(0, 0, width, height))
		pattern(out, w.Kind, bg, main, w.turn)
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

// patternShare is how far a pattern goes to the theme's main color, and
// waveDepth how much of that each wave adds.
const patternShare, waveDepth = 0.5, 0.17

// pattern draws a kind in the theme's colors, from its background to its main
// one, as it is after turn of its way round.
func pattern(out *image.RGBA, kind string, bg, main rgb, turn float64) {
	w, h := float64(out.Rect.Dx()), float64(out.Rect.Dy())
	side := math.Max(w, h)
	glow := func(x, y, cx, cy, r float64) float64 {
		d := math.Hypot(x-cx*w, y-cy*h) / (r * side)
		return math.Exp(-d * d * 2.5)
	}
	// sway is where something is on its way, from where it is at rest.
	sway := func(far, at float64) float64 { return far * (math.Sin(2*math.Pi*(turn+at)) - math.Sin(2*math.Pi*at)) }
	ax, ay := 0.05+sway(0.13, 0.05), 0.02+sway(0.09, 0.3)
	bx, by := 1+sway(0.12, 0.55), 0.45+sway(0.15, 0.1)
	cx, cy := 0.2+sway(0.17, 0.8), 1.05+sway(0.08, 0.45)
	slope := 0.35 + sway(0.45, 0)
	for y := range out.Rect.Dy() {
		fy := float64(y)
		for x := range out.Rect.Dx() {
			fx := float64(x)
			t := 0.0
			switch kind {
			case settings.BackdropGlow:
				t = 0.85*glow(fx, fy, ax, ay, 0.42) + 0.6*glow(fx, fy, bx, by, 0.36) + 0.7*glow(fx, fy, cx, cy, 0.40)
			case settings.BackdropFade:
				// Counted from the side it falls away from, so that it begins at 0.
				t = math.Pow((fy/h+fx/w*slope-min(slope, 0))/(1+math.Abs(slope)), 1.4)
			case settings.BackdropWaves:
				for n := range waveCount {
					k := float64(n)
					top := h*waveTop(n) + h*waveRise*math.Sin(fx/w*(3.2+0.7*k)+k*1.9)
					// One pixel wide, so that the edge is not a stair.
					t += waveDepth * min(max(fy-top+0.5, 0), 1)
				}
			}
			c := bg.mix(main, min(t, 1)*patternShare)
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
