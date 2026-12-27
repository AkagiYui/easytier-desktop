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
	histories map[string]*metricHistory
	window    time.Duration
	collapsed bool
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

func (p plotSpec) legend(c *ui.Context) {
	ui.Row(c).Gap(14).AlignItems(ui.Center).Children(func() {
		for _, s := range p.series {
			last := s.Points[len(s.Points)-1].Y
			value := "—"
			if !math.IsNaN(last) {
				value = p.format(last)
			}
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(9, 9).Radius(3).Background(s.Color)
				ui.Text(c, s.Label).FontSize(12).TextColor(c.Theme().TextMuted)
				ui.Text(c, value).Bold().FontSize(15)
			})
		}
	})
}

// The overview owns the charts and keeps the peer list accessible when folded.
func (a *App) overviewStats(c *ui.Context, id string) {
	s := &a.stats
	history := s.histories[id]
	if history == nil {
		return
	}
	if s.window == 0 {
		s.window = 5 * time.Minute
	}
	samples := history.recent(s.window)
	if len(samples) == 0 {
		return
	}
	end := samples[len(samples)-1].at.Local()
	kit.Card(c, kit.CardOptions{}, func() {
		ui.Row(c).FillWidth().Padding(9, 12, 9, 16).Gap(6).AlignItems(ui.Center).Children(func() {
			if !stacked(c) || !s.collapsed {
				ui.Text(c, "网络统计").FontSize(16).Bold()
			}
			if s.collapsed {
				ui.Spacer(c)
				trafficPlot(c, samples[len(samples)-1:]).legend(c)
			} else {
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
						samples = history.recent(window)
					}
				}
			}
			label, icon := "收起", lucide.ChevronUp()
			if s.collapsed {
				label, icon = "展开图表", lucide.ChevronDown()
			}
			if action(c, "toggle-charts", label, kit.ButtonGhost, icon, false) {
				s.collapsed = !s.collapsed
			}
		})
		if !s.collapsed {
			drawCharts(c, samples, end)
		}
	})
}

func drawCharts(c *ui.Context, samples []metricSample, end time.Time) {
	traffic := trafficPlot(c, samples)
	nodes := plotSpec{title: "节点数量", curve: native.CurveStep, format: func(y float64) string { return fmt.Sprintf("%.0f", y) }, series: []chart.Series{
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
		if contentWidth(c) < 780 {
			for _, p := range pair {
				p.panel(c, end)
			}
		} else {
			ui.Row(c).FillWidth().Children(func() {
				for i, p := range pair {
					column := ui.Column(c).Grow(1).MinWidth(0)
					if i > 0 {
						column.BorderWidth(0, 0, 0, 1).BorderColor(c.Theme().Border)
					}
					column.Children(func() { p.panel(c, end) })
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
	ui.Text(c, hint).Padding(0, 16, 12).FontSize(12).TextColor(c.Theme().TextMuted)
}

func (p plotSpec) panel(c *ui.Context, end time.Time) {
	ui.Column(c.Key(p.title)).FillWidth().BorderWidth(1, 0, 0, 0).BorderColor(c.Theme().Border).Padding(12, 16, 0).Gap(5).Children(func() {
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
		p.legend(c)
		height := float32(90)
		if _, h := c.Size(); h < 680 {
			height = 76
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
}
