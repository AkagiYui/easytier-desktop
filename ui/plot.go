package desktop

import (
	"math"
	"time"

	"github.com/Cyenoch/mygoui/chart"
	"github.com/Cyenoch/mygoui/theme"
	"github.com/egoist/mygo/ui"
	native "github.com/egoist/mygo/ui/chart"
)

// All series in a panel share the same ordered timestamps, including gaps.
func (p plotSpec) plot(c *ui.Context, end time.Time, x, y *chart.Domain, height float32) {
	points := p.series[0].Points
	if x == nil {
		x = &chart.Domain{Min: points[0].X, Max: points[len(points)-1].X}
	}
	scales := chart.PlotContext{X: native.NewLinear(x.Min, x.Max), Y: native.NewLinear(y.Min, y.Max)}
	stamp := func(v float64) string { return end.Add(time.Duration(v * float64(time.Second))).Format("15:04:05") }
	axes := chart.Axes(c, scales, chart.Axis{Ticks: 3, Format: stamp}, chart.Axis{Ticks: 3, Format: p.format})
	t := theme.Colors(c)
	native.Plot(c, axes, func(area ui.Element) {
		area.Label(p.title + "图表").Role(ui.RoleGroup).Focusable().FocusRing(area.FocusVisible())
		xs := make([]float32, len(points))
		for i, pt := range points {
			xs[i] = scales.X.At(pt.X)
		}
		index, px, py, announce := inspectSample(area, xs)
		area.Draw(func(paint *ui.Painter, r ui.Rect) {
			paint.Clip(r, 0, func() {
				chart.Grid(paint, r, scales, t.Border)
				ys := make([]float32, len(points))
				for _, s := range p.series {
					for i, pt := range s.Points {
						ys[i] = scales.Y.At(pt.Y)
					}
					paint.FillPath(native.Area(r, xs, nil, ys, p.curve), s.Color.Alpha(.18))
					paint.StrokePath(native.Line(r, xs, ys, p.curve), 2, s.Color)
				}
				if index < 0 {
					return
				}
				x := native.X(r, xs[index])
				paint.Line(x, r.Y, x, r.Y+r.H, 1, t.Ring)
				for _, s := range p.series {
					v := s.Points[index].Y
					if !math.IsNaN(v) {
						y := native.Y(r, scales.Y.At(v))
						paint.Fill(ui.Rect{X: x - 4, Y: y - 4, W: 8, H: 8}, s.Color, 4)
					}
				}
			})
		})
		if index >= 0 {
			desc := p.tooltip(c, area, index, stamp(points[index].X), px, py)
			area.Value(desc)
			if announce {
				c.Announce(desc)
			}
		}
	}).FillWidth().MinWidth(0).Height(height).Gap(theme.Space(3)).Padding(theme.Space(2), theme.Space(4))
}

type plotCursor struct {
	index           int
	px, py          float32
	hover, keyboard bool
}

// Re-evaluate the nearest sample even under a stationary pointer while the
// time axis is moving. Keyboard selection takes precedence until the next move.
func inspectSample(area ui.Element, xs []float32) (int, float32, float32, bool) {
	state := ui.Local(area, "cursor", func() plotCursor { return plotCursor{index: -1} })
	r := area.Bounds()
	px, py, over := area.PointerPosition()
	over = over && area.Hovered() && r.W > 0
	if over != state.hover || over && (px != state.px || py != state.py) || !area.Focused() {
		state.keyboard = false
	}
	state.px, state.py, state.hover = px, py, over
	last := len(xs) - 1
	i := min(state.index, last)
	if !state.keyboard {
		i = -1
		if over {
			i = native.Nearest(xs, px/r.W)
		}
	}
	advance := func(delta int) int {
		if i < 0 {
			if delta > 0 {
				return 0
			}
			return last
		}
		return max(0, min(last, i+delta))
	}
	page := max(1, len(xs)/10)
	key := true
	switch {
	case area.Shortcut(0, ui.KeyHome):
		i = 0
	case area.Shortcut(0, ui.KeyEnd):
		i = last
	case area.Shortcut(0, ui.KeyRight), area.Shortcut(0, ui.KeyDown):
		i = advance(1)
	case area.Shortcut(0, ui.KeyLeft), area.Shortcut(0, ui.KeyUp):
		i = advance(-1)
	case area.Shortcut(0, ui.KeyPageDown):
		i = advance(page)
	case area.Shortcut(0, ui.KeyPageUp):
		i = advance(-page)
	case i >= 0 && area.Shortcut(0, ui.KeyEscape):
		i = -1
	default:
		key = false
	}
	state.keyboard = state.keyboard || key
	state.index = i
	if state.keyboard && i >= 0 {
		px, py = xs[i]*r.W, r.H/2
	}
	return i, px, py, key
}

func (p plotSpec) tooltip(c *ui.Context, area ui.Element, index int, stamp string, px, py float32) string {
	t := theme.Colors(c)
	r := area.Bounds()
	// Keep enough space on either side of the midpoint for the cursor.
	w := min(theme.Scale(c, 134), max(0, r.W/2-8))
	h := min(theme.Scale(c, float32(28+18*len(p.series))), r.H)
	gap := min(theme.Scale(c, 12), r.W/2-w)
	left := px + gap
	if left+w > r.W {
		left = px - gap - w
	}
	left = max(0, min(left, r.W-w))
	top := max(0, min(py-h/2, r.H-h))
	description := stamp
	ui.Column(c).Absolute().Left(left).Top(top).Size(w, h).IgnoreInput(true).AccessHidden(true).
		Label(p.title+"读数").Padding(5, 9).Justify(ui.SpaceBetween).
		Background(t.Popover).Border(1, t.Border).Radius(7).Shadow(0, 2, 7, 0, ui.RGB(0, 0, 0).Alpha(.13)).
		Children(func() {
			ui.Text(c, stamp).FontSize(11).TextColor(t.MutedForeground).NoWrap()
			for _, s := range p.series {
				value := "—"
				if v := s.Points[index].Y; !math.IsNaN(v) {
					value = p.format(v)
				}
				description += "，" + s.Label + " " + value
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Children(func() {
					ui.Box(c).Size(7, 7).Radius(4).Background(s.Color)
					ui.Text(c, s.Label).FontSize(12).TextColor(t.PopoverForeground).NoWrap()
					ui.Spacer(c)
					ui.Text(c, value).FontSize(12).Bold().TextColor(t.PopoverForeground).NoWrap()
				})
			}
		})
	return description
}
