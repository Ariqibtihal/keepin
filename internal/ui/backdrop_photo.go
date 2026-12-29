package ui

import (
	"image"
	"math"

	"github.com/egoist/mygo/ui"
)

// A photo behind the pages is to be seen: a face, not a dark patch where one was.
// What limits it is the quieter of the texts that lie on it. So with a photo
// these are nearly as strong as the others (WithPhoto), which leaves the photo
// three times the light, and its tones are drawn together as a camera does for a
// screen, the brightest most, instead of each pixel giving way by itself.

// photoMuted is how much quieter than the other texts the quiet ones are on a
// photo, of what they are otherwise.
const photoMuted = 0.15

// WithPhoto gives t the texts that can be read on a photo.
func WithPhoto(t *ui.Theme) *ui.Theme {
	t.TextMuted = t.Text.Mix(t.TextMuted, photoMuted)
	return t
}

// photoBounds bounds the relative luminance of a photo in mode i, by its texts.
func (c colors) photoBounds(i int) (lo, hi float64) {
	hi = 1
	text, muted := rgbOf(c.text[i]), rgbOf(c.muted[i])
	for _, fg := range []rgb{text, text.mix(muted, photoMuted)} {
		l := fg.luminance()
		if i == 0 {
			lo = math.Max(lo, readContrast*(l+0.05)-0.05)
		} else {
			hi = math.Min(hi, (l+0.05)/readContrast-0.05)
		}
	}
	return lo, hi
}

// tone draws the tones of a photo together into what the texts allow: in the
// dark the brightest come down to it and the dark ones stay, in the light it is
// the other way round. Colors keep their hue.
func tone(img *image.RGBA, c colors, i int) {
	lo, hi := c.photoBounds(i)
	var lin [256]float64
	for v := range lin {
		if x := float64(v) / 255; x <= 0.04045 {
			lin[v] = x / 12.92
		} else {
			lin[v] = math.Pow((x+0.055)/1.055, 2.4)
		}
	}
	const steps = 4096
	var back [steps + 1]uint8 // from light to a byte, never brighter or darker than asked
	for v := range back {
		x := float64(v) / steps
		if x <= 0.0031308 {
			x *= 12.92
		} else {
			x = 1.055*math.Pow(x, 1/2.4) - 0.055
		}
		if i == 0 {
			back[v] = uint8(math.Ceil(x * 255))
		} else {
			back[v] = uint8(x * 255)
		}
	}
	// By the light of a pixel, in the dark: a curve as film has, steep where a
	// photo is dark and flat at its brightest, which is as light as it may be.
	const bend = 8
	var gain [steps + 2]float64
	gain[0] = hi * bend / math.Log1p(bend)
	for v := 1; v < len(gain); v++ {
		y := float64(v) / steps
		gain[v] = hi * math.Log1p(bend*y) / math.Log1p(bend) / y
	}
	for k := 0; k+3 < len(img.Pix); k += 4 {
		p := img.Pix[k : k+4 : k+4]
		r, g, b := lin[p[0]], lin[p[1]], lin[p[2]]
		if i == 0 {
			r, g, b = lo+(1-lo)*r, lo+(1-lo)*g, lo+(1-lo)*b
		} else {
			y := 0.2126*r + 0.7152*g + 0.0722*b
			at := int(y * steps)
			m := gain[at] + (gain[at+1]-gain[at])*(y*steps-float64(at))
			r, g, b = min(r*m, 1), min(g*m, 1), min(b*m, 1)
		}
		p[0], p[1], p[2], p[3] = back[int(r*steps)], back[int(g*steps)], back[int(b*steps)], 255
	}
}

// faded has img show through with share of itself, the rest bg.
func faded(img *image.RGBA, bg rgb, share float64) {
	if share >= 1 {
		return
	}
	var by [3][256]uint8
	for n := range by {
		for v := range by[n] {
			by[n][v] = level(bg[n] + (float64(v)-bg[n])*share)
		}
	}
	for k := 0; k+3 < len(img.Pix); k += 4 {
		p := img.Pix[k : k+3 : k+3]
		p[0], p[1], p[2] = by[0][p[0]], by[1][p[1]], by[2][p[2]]
	}
}
