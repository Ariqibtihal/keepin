package main

// changes are what Keepin changes in MyGo.
//
// On Android a page pushed past its end stretches, and springs back for half a
// second. MyGo has a finger that lands in that time catch the stretch, and
// takes the way it goes back from the stretch instead of moving the page: quick
// swipes then leave the page stuck at its end. With these the page moves at
// once and the stretch springs back meanwhile. Only Android stretches, so
// nothing changes elsewhere. TestScrollLeavesAnEndAtOnce keeps it.
//
// A finger may turn from what it drags to the list around it, so MyGo looks
// again with each move for what drags where the finger went down. A row pulled
// aside by its end has left that place, and lost the finger to what lies around
// it. With these it keeps the finger. TestSlowSwipeStays keeps it.
//
// A sheet has a soft shadow, which MyGo leaves out under the sheet only while
// that stands still. On its way, and under a finger, each frame worked it out
// for nearly the whole display, twice as long as a phone's GPU has. The page
// behind is dimmed as it is: without it a sheet looks the same.
//
// A switch turned on has a white knob on the theme's color, which may be white
// itself (a color of one's own without strength): it then takes the color of
// what is written on that. TestSwitchOnWhite keeps it.
var changes = []change{
	{"ui/touch.go", "\t\"runtime\"\n", "\t\"runtime\"\n\t\"slices\"\n"},
	{"ui/touch.go", `	if raw := o.raw[axis]; raw != 0 {
		if n := raw + d; n*raw > 0 {`, `	if o.raw[axis]*d < 0 && f.letsGo(id) {
		// A finger that turns back moves the content at once: the stretch
		// springs back meanwhile, and takes nothing of its way.
		f.startBounce(id, 0, 0)
	}
	if raw := o.raw[axis]; raw != 0 {
		if n := raw + d; n*raw > 0 {`},
	{"ui/touch.go", `	o.raw[axis] = left
	o.thrown = false
`, `	if f.letsGo(id) {
		// Further past the end while it springs back: from where it shows.
		if o.over[axis]*left > 0 {
			left += f.rawFor(id, axis, o.over[axis])
		}
		f.bouncing = slices.DeleteFunc(f.bouncing, func(b nodeID) bool { return b == id })
	}
	o.raw[axis] = left
	o.thrown = false
`},
	{"ui/mobile/controls.go", `	cupertino := Current() == Cupertino
	w, h := float32(51), float32(31)
`, `	cupertino, c := Current() == Cupertino, ui.Current()
	w, h := float32(51), float32(31)
`},
	{"ui/mobile/controls.go", `			return style.Of(style.Position(style.Absolute), style.Left(in), style.Top(in), style.Width(d), style.Height(d), style.Radius(d/2),
				style.Background(style.RGB(255, 255, 255)),`, `			face := style.RGB(255, 255, 255)
			if t := c.Theme(); on.Get() && int(t.Accent.R)+int(t.Accent.G)+int(t.Accent.B) > 690 {
				face = t.AccentText
			}
			return style.Of(style.Position(style.Absolute), style.Left(in), style.Top(in), style.Width(d), style.Height(d), style.Radius(d/2),
				style.Background(face),`},
	{"ui/mobile/sheet.go", ` style.Shadow(style.BoxShadow{Y: -2, Blur: 16, Color: style.RGBA(0, 0, 0, 0.18)}),`, ""},
	{"ui/touch.go", `toward); d != 0 && d != e.pressed {`, `toward); d != 0 && d != e.pressed && !(e.pressTaken && f.dragsPress(axis)) {
				// What a finger drags already moved away from where the
				// finger went down, and keeps it all the same.`},
	{"ui/touch.go", `func (f *fingers) catchBounces() {
	for _, id := range f.bouncing {
`, `func (f *fingers) catchBounces() {
	kept := f.bouncing[:0]
	for _, id := range f.bouncing {
		if f.letsGo(id) {
			kept = append(kept, id)
			continue
		}
`},
	{"ui/touch.go", `			f.caught = append(f.caught, id)
		}
	}
	f.bouncing = f.bouncing[:0]
}
`, `			f.caught = append(f.caught, id)
		}
	}
	f.bouncing = kept
}

// KeepinPatched tells that this MyGo has Keepin's changes.
const KeepinPatched = true

// letsGo reports whether id only stretches past its ends, as on Android: its
// content is where it is, so a finger has nothing to catch or to undo.
func (f *fingers) letsGo(id nodeID) bool {
	return overscrollKind == overscrollStretch && !f.pulls(id)
}
`},
}
