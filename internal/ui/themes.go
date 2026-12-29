package ui

// recipe makes the colors of a tint from Keepin's own: the hue of what is
// quiet (backgrounds, lines, texts) and how much of it there is, the hue of
// the main button and how strong that is in light and dark, and whether the
// dark is black.
type recipe struct {
	quiet, tinge, main float64
	strong             [2]float64
	black              bool
}

// recipes are the tints beside those written out in tints. TestContrast checks
// every one, in light and dark.
var recipes = map[string]recipe{
	"ink":      {quiet: 270, tinge: 0.5, main: 270, strong: [2]float64{0.015, 0.01}, black: true},
	"slate":    {quiet: 250, tinge: 1.1, main: 250, strong: [2]float64{0.045, 0.04}},
	"indigo":   {quiet: 278, tinge: 1.5, main: 278, strong: [2]float64{0.19, 0.11}},
	"reef":     {quiet: 200, tinge: 1.5, main: 32, strong: [2]float64{0.15, 0.13}},
	"mint":     {quiet: 175, tinge: 1.4, main: 178, strong: [2]float64{0.10, 0.12}},
	"matcha":   {quiet: 122, tinge: 1.6, main: 126, strong: [2]float64{0.11, 0.13}},
	"turmeric": {quiet: 85, tinge: 1.8, main: 78, strong: [2]float64{0.10, 0.15}},
	"coffee":   {quiet: 58, tinge: 1.7, main: 52, strong: [2]float64{0.065, 0.06}},
	"chili":    {quiet: 25, tinge: 1.1, main: 27, strong: [2]float64{0.18, 0.12}},
	"rose":     {quiet: 5, tinge: 1.5, main: 5, strong: [2]float64{0.16, 0.11}},
	"candy":    {quiet: 345, tinge: 1.9, main: 300, strong: [2]float64{0.20, 0.13}},
	"neon":     {quiet: 300, tinge: 0.8, main: 142, strong: [2]float64{0.15, 0.24}, black: true},
}

// ownColors are the colors a user mixes: strength 50 is about that of the
// ready-made ones. Weaker ones grow paler on the dark and deeper on the light, to
// white and near black at 0.
func ownColors(hue, strength int) colors {
	h, k := float64(hue), float64(strength)/50
	c := recipe{quiet: h, tinge: 1.1 * k, main: h, strong: [2]float64{0.10 * k, 0.085 * k}}.colors()
	if f := float64(strength) / 40; f < 1 {
		c.primary = [2]string{oklch(0.17+0.28*f, 0.10*k, h), oklch(1-0.2*f, 0.085*k, h)}
	}
	return c
}
