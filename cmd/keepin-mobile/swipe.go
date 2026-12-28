package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// swipeAction is a button that a row moved aside uncovers.
type swipeAction struct {
	label    string
	icon     *ui.SVG
	bg, text s.Color
	do       func()
}

// swiped is the row that shows its actions, where it rests. One at a time.
type swiped struct{ row *ui.Signal[ui.Point] }

// close puts the row back, and tells whether one was open.
func (w *swiped) close() bool {
	if w.row == nil {
		return false
	}
	row := w.row
	w.row = nil
	row.Set(ui.Point{})
	return true
}

// swipeWidth is the room of an action, and swipeGap what is around its tile.
const swipeWidth, swipeGap = 84, 6

// swipeRow is a row that a finger moves aside: to the right it uncovers
// leading, to the left trailing. It follows a finger sideways itself, as
// followThumb asks for; MyGo chooses again with each move, so a thumb that
// sets off sideways on it and goes on along the list scrolls the list, and the
// row goes back. What it uncovers is made only then, and only then has the row
// a color of its own: at rest it is drawn as it was, and a screen reader finds
// the same actions behind the row's own button.
func (a *app) swipeRow(leading, trailing []swipeAction, content func()) {
	room := func(list []swipeAction) float32 { return float32(len(list) * swipeWidth) }
	left, right := room(leading), room(trailing)
	if left+right == 0 {
		content()
		return
	}
	at, shown := ui.NewSignal(ui.Point{}), ui.NewSignal(ui.Point{})
	aside := ui.NewMemo(func() bool { return shown.Get().X != 0 || at.Get().X != 0 })
	points := []ui.Point{{}}
	if left > 0 {
		points = append(points, ui.Point{X: left})
	}
	if right > 0 {
		points = append(points, ui.Point{X: -right})
	}
	ui.OnCleanup(func() {
		if a.swiped.row == at {
			a.swiped.row = nil
		}
	})
	ui.Box().Style(s.Width(s.Fill), s.Overflow(s.Clip), s.Radius(14)).Children(func() {
		ui.Show(aside.Get, func() {
			a.swipeActions(leading, s.Left(0), func() bool { return shown.Get().X > 0 })
			a.swipeActions(trailing, s.Right(0), func() bool { return shown.Get().X < 0 })
		})
		ui.Box().Style(s.Width(s.Fill), s.When(aside.Get, s.Of(s.Background(s.Palette.Background)))).
			Draggable(at, ui.DraggableOptions{Axis: s.Horizontal, Bounds: &ui.Rect{X: -right, W: left + right}, Snap: ui.Nearest(points...), Shown: shown,
				OnDragEnd: func(ui.Point) {
					if a.swiped.row != at {
						a.swiped.close()
					}
					if at.Peek().X != 0 {
						a.swiped.row = at
					}
				}}).
			PassThrough(true).Role(ui.RoleNone).Children(content)
	})
}

// swipeActions are the buttons at one side of a row, there while it uncovers
// that side.
func (a *app) swipeActions(list []swipeAction, side s.Attr, there func() bool) {
	if len(list) == 0 {
		return
	}
	ui.Row().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), side, s.Align(s.Stretch)).Hidden(func() bool { return !there() }).Children(func() {
		for _, act := range list {
			ui.ButtonBase().Style(s.Width(swipeWidth-swipeGap), s.Margin(swipeGap/2), s.Padding(4), s.Direction(s.Vertical), s.Align(s.Center), s.Justify(s.Center),
				s.Gap(4), s.Radius(14), s.Background(act.bg), s.TextColor(act.text), s.Pressed(s.Opacity(0.8))).Label(act.label).OnClick(func() {
				a.swiped.close()
				act.do()
			}).Children(func() {
				glyph(act.icon, 20)
				ui.Text(act.label).Style(tight(12), s.FontWeight(s.Semibold), s.TextAlign(s.Center), s.MaxWidth(s.Fill), s.MaxLines(3), s.Ellipsis("…"))
			})
		}
	})
}
