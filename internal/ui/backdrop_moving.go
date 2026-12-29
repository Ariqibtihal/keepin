package ui

import (
	"image"
	"image/color"
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"keepin.my.id/desktop/internal/settings"
)

// A backdrop that moves (settings.Backdrop.Moves) puts down bitmaps drawn once,
// as a still one does, in other places: a glow and a fade pass from one of
// their frames to the next, waves run past, and a picture drifts. Each pixel of
// them can be read on (legible), and so can what lies between two of them. It is
// painted often enough for something this slow, and not while the window is out
// of sight. For who asks the system for less motion it stands still, and where
// the processor draws the window, as with a graphics driver that fails: every
// frame would take all of its cores.

const (
	// moveFrames are the frames of a glow or a fade, each moveStep long.
	moveFrames = 10
	moveStep   = 5 * time.Second
	// driftScale is how much larger than the window a drifting picture is.
	driftScale = 1.1
)

// pace is the time between two paintings: no shorter than its motion needs to
// look even, for each has the whole window drawn. A glow changes by a shade or
// two in a tenth of a second.
func (m *moving) pace() time.Duration {
	if len(m.frames) > 0 {
		return time.Second / 10
	}
	return time.Second / 20
}

// waveCount is the number of waves, one before the other.
const waveCount = 5

// moving is what a moving backdrop puts down: the frames of a glow or a fade,
// waves, or one picture.
type moving struct {
	frames []*ui.Bitmap
	back   s.Color // behind the waves
	waves  []wave
	photo  *ui.Bitmap
}

// wave is the crest of one, two of its periods wide, with its color below.
type wave struct {
	crest *ui.Bitmap
	color s.Color
}

// waveTop is where the crest of a wave lies at rest, and waveRise how far it
// goes from there, both of the height.
func waveTop(n int) float64 { return 0.30 + 0.16*float64(n) }

const waveRise = 0.045

// drawMoving draws w, own being the user's picture.
func drawMoving(w drawnFor, own image.Image) *moving {
	switch w.Kind {
	case settings.BackdropPicture:
		return &moving{photo: ui.NewBitmap(drawBackdrop(w, own))}
	case settings.BackdropWaves:
		return drawWaves(w)
	}
	m := &moving{}
	for n := range moveFrames {
		w.turn = float64(n) / moveFrames
		m.frames = append(m.frames, ui.NewBitmap(drawBackdrop(w, nil)))
	}
	return m
}

func drawWaves(w drawnFor) *moving {
	colors := waveColors(w)
	at := func(n int) s.Color { c := colors.RGBAAt(n, 0); return s.RGB(c.R, c.G, c.B) }
	m := &moving{back: at(0)}
	const period, height = 512, 64
	for n := range waveCount {
		c := colors.RGBAAt(n+1, 0)
		crest := image.NewNRGBA(image.Rect(0, 0, 2*period, height))
		for x := range 2 * period {
			a := float64(x) / period * 2 * math.Pi
			top := height/2 + (height/2-2)*(0.72*math.Sin(a+float64(n)*1.9)+0.28*math.Sin(2*a+float64(n)*0.7))
			for y := range height {
				crest.SetNRGBA(x, y, color.NRGBA{c.R, c.G, c.B, level(255 * min(max(float64(y)-top+0.5, 0), 1))})
			}
		}
		m.waves = append(m.waves, wave{ui.NewBitmap(crest), at(n + 1)})
	}
	return m
}

// waveColors are the colors before the first wave and below the crest of each,
// one pixel each.
func waveColors(w drawnFor) *image.RGBA {
	c, i, bg, main := w.colors()
	out := image.NewRGBA(image.Rect(0, 0, waveCount+1, 1))
	for n := range waveCount + 1 {
		p := bg.mix(main, waveDepth*float64(n)*patternShare)
		out.SetRGBA(n, 0, color.RGBA{level(p[0]), level(p[1]), level(p[2]), 255})
	}
	legible(out, c, i, float64(w.Clear)/100)
	return out
}

// paint puts m down over r as it is after t.
func (m *moving) paint(p *ui.Painter, r ui.Rect, t time.Duration) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	p.Clip(r, 0, func() {
		switch {
		case m.photo != nil:
			x, y := drift(t)
			at := covering(m.photo, r, driftScale)
			// Moved, not placed: the edges of what is placed lie on whole pixels,
			// from one to the next of which something this slow would jump.
			p.Transform(ui.Matrix{A: 1, D: 1, X: x * r.W, Y: y * r.H}, func() { p.ImageRegion(m.photo, ui.Rect{}, at) })
		case len(m.waves) > 0:
			m.paintWaves(p, r, t)
		case len(m.frames) > 0:
			n, share := between(t, len(m.frames))
			p.ImageRegion(m.frames[n], ui.Rect{}, covering(m.frames[n], r, 1))
			next := m.frames[(n+1)%len(m.frames)]
			p.ImageRegion(next, ui.Rect{}, covering(next, r, 1), ui.ImageOptions{Tint: s.RGBA(255, 255, 255, share)})
		}
	})
}

func (m *moving) paintWaves(p *ui.Painter, r ui.Rect, t time.Duration) {
	p.Fill(r, m.back, 0)
	period := max(r.W*1.4, r.H*0.7)
	high := r.H * waveRise * 2
	for n, w := range m.waves {
		x, y := waveAt(n, t)
		top := r.Y + r.H*float32(waveTop(n)) - high/2
		p.Transform(ui.Matrix{A: 1, D: 1, X: -x * period, Y: y * r.H}, func() {
			p.ImageRegion(w.crest, ui.Rect{}, ui.Rect{X: r.X, Y: top, W: 2 * period, H: high})
			// From within the crest's last lines, which are full, so that no line of
			// what is behind shows between the two.
			p.Fill(ui.Rect{X: r.X, Y: top + high - 1, W: 2 * period, H: r.H}, w.color, 0)
		})
	}
}

// waveAt is where wave n is after t: x of its period to the left, from 0 to 1,
// and y of the height down. Every other one runs the other way.
func waveAt(n int, t time.Duration) (x, y float32) {
	k := float64(n)
	_, part := math.Modf(t.Seconds()/(42+7*k) + k*0.37)
	if n%2 == 1 {
		part = 1 - part
	}
	return float32(part), float32(0.008 * math.Sin(t.Seconds()*2*math.Pi/(13+k)+k))
}

// drift is how far a picture has gone after t, of the window: never so far that
// its edge shows.
func drift(t time.Duration) (x, y float32) {
	const most = (driftScale - 1) / 2 * 0.95
	sec := t.Seconds() * 2 * math.Pi
	return float32(most * math.Sin(sec/43)), float32(most * math.Sin(sec/61))
}

// between is which of n frames shows after t, and how much of the next one.
func between(t time.Duration, n int) (at int, share float32) {
	steps, part := math.Modf(t.Seconds() / moveStep.Seconds())
	return int(steps) % n, float32(part)
}

// covering is where bm lies to cover r, scale times as large as it needs to be.
func covering(bm *ui.Bitmap, r ui.Rect, scale float32) ui.Rect {
	bw, bh := bm.Size()
	k := max(r.W/float32(bw), r.H/float32(bh)) * scale
	w, h := float32(bw)*k, float32(bh)*k
	return ui.Rect{X: r.X + (r.W-w)/2, Y: r.Y + (r.H-h)/2, W: w, H: h}
}

// drawnByGPU reports whether a frame is; those of tests are not.
var drawnByGPU = (*ui.Painter).Accelerated

// moveLayer paints m, which goes on from where it was after a rest: rest says
// when something lies over it or the device saves power, nil never.
func moveLayer(m *moving, rest func() bool) {
	var last time.Time
	var gone time.Duration
	resting := false
	var layer ui.Element
	if rest != nil {
		ui.Effect(func() {
			if resting = rest(); !resting && layer.Valid() {
				layer.Repaint()
			}
		})
	}
	ui.Box().Ref(&layer).Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(s.Fill), s.Height(s.Fill)).PassThrough(true).AccessHidden(true).
		Draw(func(p *ui.Painter, r ui.Rect) {
			if p.ReduceMotion() || !drawnByGPU(p) {
				m.paint(p, r, 0)
				return
			}
			if resting {
				last = time.Time{}
				m.paint(p, r, gone)
				return
			}
			if now := p.Now(); last.IsZero() {
				last = now
			} else { // out of sight it was not painted, and did not move
				gone += min(now.Sub(last), 4*m.pace())
				last = now
			}
			m.paint(p, r, gone)
			p.RepaintAfter(m.pace())
		})
}
