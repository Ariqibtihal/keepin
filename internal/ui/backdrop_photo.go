package ui

import (
	"image"
	"math"

	"github.com/egoist/mygo/ui"

	"keepin.my.id/desktop/internal/settings"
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

// adjust gives a photo the colors its user asked for: turned round the color
// wheel, fuller or grayer, brighter, and with more or less between its dark and
// its bright parts. Texts can be read on it all the same: tone comes after.
func adjust(img *image.RGBA, b settings.Backdrop) {
	if b.Hue == 0 && b.Sat == 0 && b.Light == 0 && b.Contrast == 0 {
		return
	}
	more := func(v int, less, most float64) float64 { // times: less at -100, most at 100
		if f := float64(v) / 100; f < 0 {
			return 1 + f*(1-less)
		} else {
			return 1 + f*(most-1)
		}
	}
	sat, contrast := more(b.Sat, 0, 2.5), more(b.Contrast, 0.25, 2.2)
	gain := math.Pow(2, 1.6*float64(b.Light)/100)
	sin, cos := math.Sincos(float64(b.Hue) * math.Pi / 180)
	sin, cos = sin*sat, cos*sat
	// The matrices of SVG's hueRotate and saturate, which keep the lightness.
	const r, g, bl = 0.2126, 0.7152, 0.0722
	m := [3][3]float64{
		{r + cos*(1-r) - sin*r, g - cos*g - sin*g, bl - cos*bl + sin*(1-bl)},
		{r - cos*r + sin*0.143, g + cos*(1-g) + sin*0.140, bl - cos*bl - sin*0.283},
		{r - cos*r - sin*(1-r), g - cos*g + sin*g, bl + cos*(1-bl) + sin*bl},
	}
	for k := 0; k+3 < len(img.Pix); k += 4 {
		p := img.Pix[k : k+4 : k+4]
		x, y, z := float64(p[0]), float64(p[1]), float64(p[2])
		for i := range m {
			p[i] = level(((m[i][0]*x+m[i][1]*y+m[i][2]*z)*gain-128)*contrast + 128)
		}
	}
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
