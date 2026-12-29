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
//
// It moves as evenly as the display shows while the app is in use, and comes to
// rest a moment after (Stir): one that went on at a lower rate looked as if the
// app stuttered whenever a list stopped, and took the battery of a phone nobody
// touched.

const (
	// moveFrames are the frames of a glow or a fade, each moveStep long.
	moveFrames = 10
	moveStep   = 5 * time.Second
	// driftRoom is how much larger than the window a drifting picture is.
	driftRoom = 0.1
)

// shape is how a user has a backdrop move: how far, and how close together its
// waves are, both times what they are made to be.
type shape struct{ force, often float64 }

func shapeOf(b settings.Backdrop) shape {
	v := shape{1 + 1.4*float64(b.Force)/100, math.Pow(3, float64(b.Often)/100)}
	if b.Force < 0 {
		v.force = 1 + 0.85*float64(b.Force)/100
	}
	return v
}

// paceOf is how fast b moves, times what it is made to: a fifth to five times.
func paceOf(b settings.Backdrop) float64 { return math.Pow(5, float64(b.Speed)/100) }

const (
	// stirFor is how long it moves on after the user did something, and
	// easeTo and easeFrom how gently it comes to rest and sets off again.
	stirFor  = 5 * time.Second
	easeTo   = 900 * time.Millisecond
	easeFrom = 250 * time.Millisecond
)

// Stirrer tells a moving backdrop that the user did something.
type Stirrer struct{ wake func() }

// Stir has it move for a while. It is the window thread's.
func (st *Stirrer) Stir() {
	if st.wake != nil {
		st.wake()
	}
}

// waveCount is the number of waves, one before the other.
const waveCount = 5

// moving is what a moving backdrop puts down: the frames of a glow or a fade,
// waves, or one picture.
//
// What is drawn is put together in a canvas far smaller than the window, which
// then covers it with one image: the waves lie over each other, and to paint each
// over the whole window took a phone's GPU more time than it has for a frame.
type moving struct {
	shape  shape
	frames []*ui.Bitmap
	back   s.Color // behind the waves
	waves  []wave
	photo  *ui.Bitmap

	canvas *ui.Canvas
	drawn  time.Duration // when what the canvas has is of
}

// canvasSide is the longer side of the canvas, in pixels: the waves have an edge,
// a glow and a fade nothing small.
func (m *moving) canvasSide() float32 {
	if len(m.waves) > 0 {
		return 880
	}
	return 420
}

// wave is the crest of one, two of its periods wide, with its colors below: where
// light falls on it, and further down.
type wave struct {
	crest     *ui.Bitmap
	lit, base s.Color
}

// waveTop is where the crest of a wave lies at rest, and waveRise how far it
// goes from there, both of the height.
func waveTop(n int) float64 { return 0.30 + 0.16*float64(n) }

const waveRise = 0.045

// wavePeriods is how many periods a crest needs, to reach across a page and one
// further, which it moves by.
func (v shape) wavePeriods() int { return max(int(math.Ceil(v.often/1.4))+1, 2) }

// drawMoving draws w, own being the user's picture.
func drawMoving(w drawnFor, own image.Image) *moving {
	switch w.Kind {
	case settings.BackdropPicture:
		return &moving{shape: shapeOf(w.Backdrop), photo: ui.NewBitmap(drawBackdrop(w, own))}
	case settings.BackdropWaves:
		return drawWaves(w)
	}
	m := &moving{shape: shapeOf(w.Backdrop)}
	for n := range moveFrames {
		w.turn = float64(n) / moveFrames
		m.frames = append(m.frames, ui.NewBitmap(drawBackdrop(w, nil)))
	}
	return m
}

func drawWaves(w drawnFor) *moving {
	colors := waveColors(w)
	at := func(n int) s.Color { c := colors.RGBAAt(n, 0); return s.RGB(c.R, c.G, c.B) }
	m := &moving{shape: shapeOf(w.Backdrop), back: at(0)}
	periods := m.shape.wavePeriods()
	period, height := int(512/max(m.shape.often, 1)), int(64*max(m.shape.force, 1))
	half := float64(height) / 2
	for n := range waveCount {
		c := colors.RGBAAt(2*n+1, 0)
		crest := image.NewNRGBA(image.Rect(0, 0, periods*period, height))
		for x := range periods * period {
			a := float64(x) / float64(period) * 2 * math.Pi
			top := half + (half-2)*(0.72*math.Sin(a+float64(n)*1.9)+0.28*math.Sin(2*a+float64(n)*0.7))
			for y := range height {
				crest.SetNRGBA(x, y, color.NRGBA{c.R, c.G, c.B, level(255 * min(max(float64(y)-top+0.5, 0), 1))})
			}
		}
		m.waves = append(m.waves, wave{ui.NewBitmap(crest), at(2*n + 1), at(2*n + 2)})
	}
	return m
}

// waveColors are the color before the first wave and the two of each, one pixel
// each.
func waveColors(w drawnFor) *image.RGBA {
	c, i := w.colors()
	p := w.paints()
	all := []rgb{p.bg}
	for n := range waveCount {
		lit, base := p.waveOf(n)
		all = append(all, lit, base)
	}
	out := image.NewRGBA(image.Rect(0, 0, len(all), 1))
	for x, c := range all {
		out.SetRGBA(x, 0, color.RGBA{level(c[0]), level(c[1]), level(c[2]), 255})
	}
	legible(out, c, i, float64(w.Clear)/100)
	return out
}

// paint puts m down over r as it is after t.
func (m *moving) paint(p *ui.Painter, r ui.Rect, t time.Duration) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	if m.photo != nil {
		p.Clip(r, 0, func() {
			x, y := m.shape.drift(t)
			at := covering(m.photo, r, float32(1+driftRoom*m.shape.force))
			// Moved, not placed: the edges of what is placed lie on whole pixels,
			// from one to the next of which something this slow would jump.
			p.Transform(ui.Matrix{A: 1, D: 1, X: x * r.W, Y: y * r.H}, func() { p.ImageRegion(m.photo, ui.Rect{}, at) })
		})
		return
	}
	k := m.canvasSide() / max(r.W, r.H)
	w, h := max(int(r.W*k), 1), max(int(r.H*k), 1)
	anew := m.canvas == nil
	if !anew {
		cw, ch := m.canvas.Size()
		anew = cw != w || ch != h
	}
	if anew {
		m.canvas = ui.NewCanvas(w, h)
	}
	if anew || t != m.drawn {
		m.drawn = t
		m.canvas.Draw(p, func(cp *ui.Painter) { m.scene(cp, ui.Rect{W: float32(w), H: float32(h)}, t) })
	}
	p.ImageRegion(m.canvas.Bitmap(), ui.Rect{}, r)
}

// scene paints what is drawn over r.
func (m *moving) scene(p *ui.Painter, r ui.Rect, t time.Duration) {
	if len(m.waves) > 0 {
		m.paintWaves(p, r, t)
		return
	}
	n, share := between(t, len(m.frames))
	p.ImageRegion(m.frames[n], ui.Rect{}, covering(m.frames[n], r, 1))
	next := m.frames[(n+1)%len(m.frames)]
	p.ImageRegion(next, ui.Rect{}, covering(next, r, 1), ui.ImageOptions{Tint: s.RGBA(255, 255, 255, share)})
}

func (m *moving) paintWaves(p *ui.Painter, r ui.Rect, t time.Duration) {
	p.Fill(r, m.back, 0)
	period := max(r.W*1.4, r.H*0.7) / float32(m.shape.often)
	wide := period * float32(m.shape.wavePeriods())
	rise := float32(waveRise * m.shape.force)
	high := r.H * rise * 2
	for n, w := range m.waves {
		x, y := waveAt(n, t)
		y *= float32(m.shape.force)
		top := r.Y + r.H*float32(waveTop(n)) - high/2
		// As far down as the next one can leave bare.
		end := r.Y + r.H*1.02
		if n+1 < len(m.waves) {
			end = r.Y + r.H*(float32(waveTop(n+1))+rise+0.02*max(float32(m.shape.force), 1))
		}
		p.Transform(ui.Matrix{A: 1, D: 1, X: -x * period, Y: y * r.H}, func() {
			p.ImageRegion(w.crest, ui.Rect{}, ui.Rect{X: r.X, Y: top, W: wide, H: high})
			// From within the crest's last lines, which are full, so that no line of
			// what is behind shows between the two.
			below, light := top+high-1, r.H*waveLight
			p.FillGradient(ui.Rect{X: r.X, Y: below, W: wide, H: light + 1}, ui.LinearGradient{Angle: 180, From: w.lit, To: w.base}, 0)
			p.Fill(ui.Rect{X: r.X, Y: below + light, W: wide, H: max(end-below-light, 1)}, w.base, 0)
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
func (v shape) drift(t time.Duration) (x, y float32) {
	most := driftRoom * v.force / 2 * 0.95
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
// when something lies over it or the device saves power, nil never. Without a
// stirrer it never comes to rest by itself.
func moveLayer(m *moving, o BackdropOptions, gone *time.Duration) {
	rest, stir := o.Rest, o.Stir
	c := ui.Current()
	var last, until time.Time
	speed, resting := 0.0, false
	pace, always := 1.0, false
	var layer ui.Element
	wake := func() {
		until = c.Now().Add(stirFor)
		if last.IsZero() && layer.Valid() { // it stands still
			layer.Repaint()
		}
	}
	if stir != nil {
		stir.wake = wake
	}
	if rest != nil {
		ui.Effect(func() {
			if resting = rest(); !resting {
				wake()
			}
		})
	}
	ui.Effect(func() {
		b := o.Kind()
		if pace, always = paceOf(b), b.Always; always {
			wake()
		}
	})
	ui.Box().Ref(&layer).Style(o.place()).PassThrough(true).AccessHidden(true).
		Draw(func(p *ui.Painter, r ui.Rect) {
			if p.ReduceMotion() || !drawnByGPU(p) {
				m.paint(p, r, 0)
				return
			}
			if resting {
				last = time.Time{}
				m.paint(p, r, *gone)
				return
			}
			now := p.Now()
			if until.IsZero() {
				until = now.Add(stirFor)
			}
			if !last.IsZero() { // out of sight it was not painted, and did not move
				step := min(now.Sub(last), 100*time.Millisecond)
				to, ease := 1.0, easeFrom
				if stir != nil && !always && now.After(until) {
					to, ease = 0, easeTo
				}
				speed += (to - speed) * (1 - math.Exp(-step.Seconds()/ease.Seconds()))
				*gone += time.Duration(float64(step) * speed * pace)
				if to == 0 && speed < 0.02 {
					speed, last = 0, time.Time{}
					m.paint(p, r, *gone)
					return
				}
			}
			last = now
			m.paint(p, r, *gone)
			if len(m.frames) > 0 && pace < 3 {
				p.RepaintAfter(time.Duration(float64(time.Second) / 15 / max(pace, 1))) // it changes by a shade or two in a tenth of a second
			} else {
				p.AnimationFrame()
			}
		})
}
