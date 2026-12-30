package settings

import (
	"fmt"
	"slices"
)

// Tints are the ready-made tints in the order they are offered.
func Tints() []string {
	return []string{TintKeepin, TintSea, TintForest, TintDusk, TintOrchid, "ink", "slate", "indigo", "reef", "mint", "matcha",
		"turmeric", "coffee", "chili", "rose", "candy", "neon"}
}

// keepinDark names Keepin's own colors where "" stands for none chosen.
const keepinDark = "keepin"

// OwnTint names the colors a user mixes: a hue in degrees and how strong it
// is, 0 to 100. Both go in steps, so that near ones are the same.
func OwnTint(hue, strength int) string {
	const h, c = 5, 10
	hue = ((hue%360+360)%360 + h/2) / h * h % 360
	strength = min(max((strength+c/2)/c*c, 0), 100)
	return fmt.Sprintf("own:%d:%d", hue, strength)
}

// ReadOwnTint reads a name of OwnTint.
func ReadOwnTint(tint string) (hue, strength int, ok bool) {
	if n, err := fmt.Sscanf(tint, "own:%d:%d", &hue, &strength); n != 2 || err != nil || OwnTint(hue, strength) != tint {
		return 0, 0, false
	}
	return hue, strength, true
}

func knownTint(tint string) bool {
	_, _, own := ReadOwnTint(tint)
	return own || slices.Contains(Tints(), tint)
}

// DarkTint is the tint shown in the dark: Tint, unless the user chose another
// one for it.
func (s Settings) DarkTint() string {
	switch s.TintDark {
	case "":
		return s.Tint
	case keepinDark:
		return TintKeepin
	}
	return s.TintDark
}

// SetDarkTint chooses tint for the dark, apart from Tint.
func (s *Settings) SetDarkTint(tint string) {
	if s.TintDark = tint; tint == TintKeepin {
		s.TintDark = keepinDark
	}
}

// Backdrops: what shows behind the pages. BackdropPicture is a picture of the
// user's own, kept in Keepin's data folder.
const (
	BackdropNone    = ""
	BackdropGlow    = "glow"
	BackdropFade    = "fade"
	BackdropWaves   = "waves"
	BackdropPicture = "picture"
)

// Backdrops are the backdrops in the order they are offered.
func Backdrops() []string {
	return []string{BackdropNone, BackdropGlow, BackdropFade, BackdropWaves, BackdropPicture}
}

// Backdrop is what shows behind the pages: how clearly, and how blurred for a
// picture, both 0 to 100, and whether it moves.
type Backdrop struct {
	Kind  string `json:"kind"`
	Clear int    `json:"clear"`
	Blur  int    `json:"blur,omitempty"`
	Moves bool   `json:"moves,omitempty"`
	// Mix is a tint whose color a drawn one has beside the theme's, "" for none.
	Mix string `json:"mix,omitempty"`
	// X and Y place a picture, from -500 to 500 of what of it is out of sight on
	// either side, and Zoom is how many percent larger than needed it is.
	X    int `json:"x,omitempty"`
	Y    int `json:"y,omitempty"`
	Zoom int `json:"zoom,omitempty"`
	// Hue turns the colors of a picture, by -180 to 180 degrees; Sat, Light and
	// Contrast are more or less of what it has, from -100 to 100.
	Hue      int `json:"hue,omitempty"`
	Sat      int `json:"sat,omitempty"`
	Light    int `json:"light,omitempty"`
	Contrast int `json:"contrast,omitempty"`
	// Speed, Force and Often are how fast it moves, how far, and how close
	// together its waves are, each from -100 to 100 around how it is made to be.
	// The waves' height and number are those of a still one, too.
	Speed int `json:"speed,omitempty"`
	Force int `json:"force,omitempty"`
	Often int `json:"often,omitempty"`
	// Always has it move on while the user does nothing.
	Always bool `json:"always,omitempty"`
}

// ClearDefault is how clearly a backdrop shows at first.
const ClearDefault = 75

// RowsDefault is how solid the cards behind the downloads are at first.
const RowsDefault = 50

// RowsShare is how solid those cards are, in percent.
func (s Settings) RowsShare() int {
	if s.Rows == nil {
		return RowsDefault
	}
	return *s.Rows
}

// SetRowsShare makes them as solid as percent says.
func (s *Settings) SetRowsShare(percent int) {
	percent = min(max(percent, 0), 100)
	s.Rows = &percent
}

// MaxZoom is the largest Zoom of a Backdrop.
const MaxZoom = 200

func (b Backdrop) normal() Backdrop {
	if b.Kind == BackdropNone || !slices.Contains(Backdrops(), b.Kind) {
		return Backdrop{}
	}
	b.Clear, b.Blur = min(max(b.Clear, 0), 100), min(max(b.Blur, 0), 100)
	b.X, b.Y, b.Zoom = min(max(b.X, -500), 500), min(max(b.Y, -500), 500), min(max(b.Zoom, 0), MaxZoom)
	for _, v := range []*int{&b.Speed, &b.Force, &b.Often, &b.Sat, &b.Light, &b.Contrast} {
		*v = min(max(*v, -100), 100)
	}
	b.Hue = min(max(b.Hue, -180), 180)
	if b.Mix != "" && !knownTint(b.Mix) {
		b.Mix = ""
	}
	return b
}

func normalLook(s *Settings) {
	if !knownTint(s.Tint) {
		s.Tint = TintKeepin
	}
	if s.TintDark != "" && s.TintDark != keepinDark && !knownTint(s.TintDark) {
		s.TintDark = ""
	}
	s.Backdrop = s.Backdrop.normal()
	if s.Rows != nil {
		s.SetRowsShare(*s.Rows)
	}
}
