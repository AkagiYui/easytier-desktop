package desktop

import (
	"fmt"
	"math"
	"time"

	"github.com/Cyenoch/mygoicons/lucide"
	kit "github.com/Cyenoch/mygoui"
	"github.com/Cyenoch/mygoui/chart"
	"github.com/egoist/mygo/ui"
	native "github.com/egoist/mygo/ui/chart"
)

type statistics struct {
	history metricHistory
	window  time.Duration
}

func rateLabel(v float64) string {
	if math.IsNaN(v) {
		return "—"
	}
	for _, u := range []string{"B/s", "KB/s", "MB/s", "GB/s", "TB/s"} {
		if v < 1024 || u == "TB/s" {
			if v >= 100 || v == math.Trunc(v) {
				return fmt.Sprintf("%.0f %s", v, u)
			}
			return fmt.Sprintf("%.1f %s", v, u)
		}
		v /= 1024
	}
	return "—"
}

type plotSpec struct {
	title  string
	series []chart.Series
	format func(float64) string
	curve  native.Curve
}

func metricSeries(samples []metricSample, id, name string, color ui.Color, get func(metricSample) float64) chart.Series {
	end := samples[len(samples)-1].at
	points := make([]chart.Point, len(samples))
	for i, m := range samples {
		points[i] = chart.Point{X: m.at.Sub(end).Seconds(), Y: get(m)}
	}
	return chart.Series{ID: id, Label: name, Color: color, Kind: chart.AreaSeries, Points: points}
}

func trafficPlot(c *ui.Context, samples []metricSample) plotSpec {
	return plotSpec{title: "收发速率", format: rateLabel, series: []chart.Series{
		metricSeries(samples, "rx", "接收", c.Theme().Accent, func(m metricSample) float64 { return m.receive }),
		metricSeries(samples, "tx", "发送", chart.SeriesColor(c, 1), func(m metricSample) float64 { return m.send }),
	}}
}

func peakValue(s chart.Series) float64 {
	peak := -1.0
	for _, pt := range s.Points {
		if pt.Y > peak {
			peak = pt.Y
		}
	}
	return peak
}

func (p plotSpec) domain() *chart.Domain {
	peak := -1.0
	for _, s := range p.series {
		peak = max(peak, peakValue(s))
	}
	if peak < 0 {
		return nil
	}
	top := max(1, peak*1.12)
	if p.curve == native.CurveStep {
		top = max(3, math.Ceil(peak))
	}
	return &chart.Domain{Min: 0, Max: top}
}

func (p plotSpec) legend(c *ui.Context, condensed bool) {
	gap, size := float32(20), float32(19)
	if condensed {
		gap, size = 12, 14
	}
	ui.Row(c).Gap(gap).AlignItems(ui.Center).Children(func() {
		for _, s := range p.series {
			last := s.Points[len(s.Points)-1].Y
			value := "—"
			if !math.IsNaN(last) {
				value = p.format(last)
			}
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(9, 9).Radius(3).Background(s.Color)
				ui.Text(c, s.Label).FontSize(12).TextColor(c.Theme().TextMuted)
				ui.Text(c, value).Bold().FontSize(size)
			})
		}
	})
}

// Keep the overview small enough to leave the peer list in view.
func (a *App) ratePreview(c *ui.Context) {
	samples := a.stats.history.recent(time.Minute)
	p := trafficPlot(c, samples)
	kit.Card(c, kit.CardOptions{}, func() {
		ui.Row(c).FillWidth().Padding(10, 16).Gap(10).AlignItems(ui.Center).Children(func() {
			p.legend(c, true)
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				if y := p.domain(); !stacked(c) && len(samples) > 2 && y != nil {
					_, _ = chart.Sparkline(c.Key("rate-trend"), chart.CartesianOptions{
						Options: chart.Options{Label: "近 1 分钟收发速率", Height: 38}, Series: p.series, YDomain: y,
					})
				}
			})
			if action(c, "view-stats", "统计图表", kit.ButtonGhost, lucide.ChartLine(), false) {
				a.page = "stats"
			}
		})
	})
}

func (a *App) statisticsPage(c *ui.Context) {
	s := &a.stats
	if s.window == 0 {
		s.window = 5 * time.Minute
	}
	samples := s.history.recent(s.window)
	if !a.hasSample() || len(samples) == 0 {
		card(c, func() {
			if a.connected && a.snapshot.ObservedState == "Running" {
				section(c, "等待网络采样", "取得有效数据后，图表会自动更新。")
			} else {
				section(c, "尚未连接网络", "连接后可查看收发速率、在线节点、延迟与丢包率。")
				if action(c, "stats-networks", "我的网络", kit.ButtonOutline, lucide.Network(), false) {
					a.page = "networks"
				}
			}
		})
		return
	}
	end := samples[len(samples)-1].at.Local()
	ui.Row(c).FillWidth().Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
		space := contentWidth(c) - 262
		if !stacked(c) {
			space -= 140
		}
		if p, ok := a.displayProfile(); ok {
			ui.Text(c, p.Name).FontSize(17).Bold().MaxLines(1).Ellipsis("…").Tooltip(p.Name).MaxWidth(space)
		}
		if !stacked(c) {
			ui.Text(c, "采样 "+end.Format("15:04:05")).FontSize(12).TextColor(c.Theme().TextMuted)
		}
		ui.Spacer(c)
		for _, n := range []int{1, 5, 15} {
			window := time.Duration(n) * time.Minute
			variant := kit.ButtonGhost
			if window == s.window {
				variant = kit.ButtonPrimary
			}
			label := fmt.Sprintf("%d 分钟", n)
			if action(c, "stats-"+label, label, variant, nil, false) {
				s.window = window
				samples = s.history.recent(window)
			}
		}
	})
	traffic := trafficPlot(c, samples)
	nodes := plotSpec{title: "在线节点", curve: native.CurveStep, format: func(y float64) string { return fmt.Sprintf("%.0f", y) }, series: []chart.Series{
		metricSeries(samples, "online", "在线", c.Theme().Accent, func(m metricSample) float64 { return m.online }),
		metricSeries(samples, "direct", "直连", chart.SeriesColor(c, 1), func(m metricSample) float64 { return m.direct }),
	}}
	delay := plotSpec{title: "节点延迟", format: func(y float64) string { return fmt.Sprintf("%.1f ms", y) }, series: []chart.Series{
		metricSeries(samples, "latency", "平均", chart.SeriesColor(c, 1), func(m metricSample) float64 { return m.latency }),
	}}
	lossColor := chart.SeriesColor(c, 0)
	if c.Theme().Dark {
		lossColor = ui.Hex("#FF985E")
	}
	loss := plotSpec{title: "节点丢包率", format: func(y float64) string { return fmt.Sprintf("%.1f%%", y) }, series: []chart.Series{
		metricSeries(samples, "loss", "平均", lossColor, func(m metricSample) float64 { return m.loss }),
	}}
	for _, pair := range [][2]plotSpec{{traffic, nodes}, {delay, loss}} {
		if contentWidth(c) < 820 {
			for _, p := range pair {
				p.panel(c, end)
			}
		} else {
			ui.Row(c).FillWidth().Gap(gap).AlignItems(ui.Start).Children(func() {
				for _, p := range pair {
					ui.Column(c).Grow(1).MinWidth(0).Children(func() { p.panel(c, end) })
				}
			})
		}
	}
	hint := "仅保留本次连接最近 15 分钟的采样。延迟和丢包率按有数据的对端取平均。"
	for _, m := range samples {
		if m.partial {
			hint += " 部分采样的节点列表不完整，均值仅覆盖已返回的节点，直连数留空。"
			break
		}
	}
	ui.Text(c, hint).FontSize(12).TextColor(c.Theme().TextMuted)
}

func (p plotSpec) panel(c *ui.Context, end time.Time) {
	kit.Card(c.Key(p.title), kit.CardOptions{}, func() {
		ui.Column(c).FillWidth().Padding(16, 16, 8).Gap(9).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Text(c, p.title).FontSize(16).Bold()
				ui.Spacer(c)
				for _, series := range p.series {
					peak := peakValue(series)
					if peak < 0 {
						continue
					}
					label := "峰值 "
					if len(p.series) > 1 {
						label = series.Label + label
					}
					ui.Text(c, label+p.format(peak)).FontSize(12).TextColor(c.Theme().TextMuted)
				}
			})
			p.legend(c, stacked(c))
			height := float32(136)
			if _, h := c.Size(); h < 680 {
				height = 106
			}
			y := p.domain()
			if y == nil || len(p.series[0].Points) < 2 {
				hint := "暂无可用的节点数据"
				if y != nil || p.series[0].ID == "rx" {
					hint = "等待下一次采样"
				}
				ui.Box(c).FillWidth().Height(height + 58).Center().Children(func() {
					ui.Text(c, hint).FontSize(13).TextColor(c.Theme().TextMuted)
				})
				return
			}
			// Reserve space for the keyboard/pointer readout so hovering a
			// chart doesn't push the next row away from the cursor.
			area := ui.Column(c).FillWidth().MinWidth(0).MinHeight(height + 58)
			state := ui.Local(area, "inspect", func() chart.State { return chart.State{Selected: -1} })
			area.Children(func() {
				_, err := chart.Composed(c, chart.CartesianOptions{
					Options: chart.Options{Label: p.title, Height: height, State: state},
					Series:  p.series, Curve: p.curve, YDomain: y,
					XAxis: chart.Axis{Ticks: 3, Format: func(v float64) string { return end.Add(time.Duration(v * float64(time.Second))).Format("15:04:05") }},
					YAxis: chart.Axis{Ticks: 3, Format: p.format},
				})
				if err != nil {
					ui.Text(c, "图表数据暂不可用").TextColor(c.Theme().TextMuted)
				}
			})
		})
	})
}
