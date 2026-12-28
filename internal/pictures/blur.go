package pictures

import (
	"image"

	"golang.org/x/image/draw"
)

// Blurred is img without its transparency, blurred by about radius pixels. It
// takes a while: call it off the window's thread.
func Blurred(img image.Image, radius int) *image.RGBA {
	b := img.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(out, out.Bounds(), image.Black, image.Point{}, draw.Src)
	draw.Draw(out, out.Bounds(), img, b.Min, draw.Over)
	if radius < 1 {
		return out
	}
	// Three box blurs make about a Gaussian one.
	w, h := out.Rect.Dx(), out.Rect.Dy()
	line := make([]uint8, 4*max(w, h))
	for range 3 {
		for y := range h {
			boxBlur(out.Pix[y*out.Stride:], line, w, 4, radius)
		}
		for x := range w {
			boxBlur(out.Pix[4*x:], line, h, out.Stride, radius)
		}
	}
	return out
}

// boxBlur averages each of n pixels, step bytes apart, with those within r of
// it, the ends standing for what is past them.
func boxBlur(p, line []uint8, n, step, r int) {
	for i := range n {
		copy(line[4*i:4*i+3], p[i*step:])
	}
	at := func(i int) int { return 4 * min(max(i, 0), n-1) }
	size := 2*r + 1
	for c := range 3 {
		sum := 0
		for i := -r; i <= r; i++ {
			sum += int(line[at(i)+c])
		}
		for i := range n {
			p[i*step+c] = uint8((sum + size/2) / size)
			sum += int(line[at(i+r+1)+c]) - int(line[at(i-r)+c])
		}
	}
}
