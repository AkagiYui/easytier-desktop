package desktop

import (
	"fmt"
	"math"
	"time"

	kit "github.com/Cyenoch/mygoui"
	"github.com/Cyenoch/mygoui/chart"
	"github.com/Cyenoch/mygoui/theme"
	"github.com/egoist/mygo/ui"
	native "github.com/egoist/mygo/ui/chart"
)

type statistics struct {
	histories map[string]*metricHistory
	window    time.Duration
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
			item := ui.Row(c.Key(s.ID)).Gap(6).AlignItems(ui.Center)
			if !math.IsNaN(last) && p.curve != native.CurveStep {
				animated := item.Animate("reading", float32(last), chartDuration)
				if animated != float32(last) {
					value = p.format(float64(animated))
				}
			}
			item.Children(func() {
				ui.Box(c).Size(9, 9).Radius(3).Background(s.Color)
				ui.Text(c, s.Label).FontSize(12).TextColor(c.Theme().TextMuted)
				ui.Text(c, value).Bold().FontSize(15)
			})
		}
	})
}

const chartDuration = 340 * time.Millisecond

// Move the time viewport over the original measurements. Keep the outgoing
// samples just until they slide out of view, without interpolating across gaps.
type chartSweep struct {
	previous, current []metricSample
	started           time.Time
}

func (s *chartSweep) frame(samples []metricSample, now time.Time, reduce bool) ([]metricSample, *chart.Domain) {
	end := samples[len(samples)-1].at
	if len(s.current) == 0 || !end.Equal(s.current[len(s.current)-1].at) {
		s.previous, s.current, s.started = s.current, samples, now
	}
	elapsed := now.Sub(s.started)
	if reduce || elapsed >= chartDuration || len(s.previous) < 2 || len(samples) < 2 {
		s.previous = nil
		return samples, nil
	}
	last := s.previous[len(s.previous)-1].at
	if !last.Equal(samples[len(samples)-2].at) || end.Sub(last) > 30*time.Second {
		s.previous = nil
		return samples, nil
	}
	remain := 1 - float64(ui.EaseOut(float32(elapsed)/float32(chartDuration)))
	x := &chart.Domain{Min: samples[0].at.Sub(end).Seconds() + remain*s.previous[0].at.Sub(samples[0].at).Seconds(), Max: remain * last.Sub(end).Seconds()}
	if s.previous[0].at.Before(samples[0].at) {
		merged := make([]metricSample, 0, len(s.previous)+1)
		merged = append(merged, s.previous...)
		samples = append(merged, samples[len(samples)-1])
	}
	return samples, x
}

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
			ui.Text(c, "网络统计").FontSize(16).Bold()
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
		})
		// Changing network, instance or range starts a new inspection and animation.
		key := struct {
			ID, Epoch, Instance string
			Window              time.Duration
		}{id, history.epoch, history.instance, s.window}
		plots := ui.Column(c.Key(key)).FillWidth()
		sweep := ui.Local(plots, "timeline", func() chartSweep { return chartSweep{} })
		points, x := sweep.frame(samples, c.Now(), c.Preferences().ReduceMotion)
		if x != nil {
			c.AnimationFrame()
		}
		plots.Children(func() { drawCharts(c, points, end, x) })
	})
}

func drawCharts(c *ui.Context, samples []metricSample, end time.Time, x *chart.Domain) {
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
				p.panel(c, end, x)
			}
		} else {
			ui.Row(c).FillWidth().Children(func() {
				for i, p := range pair {
					column := ui.Column(c).Grow(1).MinWidth(0)
					if i > 0 {
						column.BorderWidth(0, 0, 0, 1).BorderColor(c.Theme().Border)
					}
					column.Children(func() { p.panel(c, end, x) })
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

func (p plotSpec) panel(c *ui.Context, end time.Time, x *chart.Domain) {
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
		// The chart toolkit adds an in-flow readout on hover and keyboard selection.
		// Keep the same fixed slot for the axes and readout even when nothing is selected.
		slot := theme.Scale(c, height+86)
		y := p.domain()
		if y == nil || len(p.series[0].Points) < 2 {
			hint := "暂无可用的节点数据"
			if y != nil || p.series[0].ID == "rx" {
				hint = "等待下一次采样"
			}
			ui.Box(c).FillWidth().Height(slot).Center().Children(func() {
				ui.Text(c, hint).FontSize(13).TextColor(c.Theme().TextMuted)
			})
			return
		}
		area := ui.Column(c).FillWidth().MinWidth(0).Height(slot).Shrink(0)
		if p.curve != native.CurveStep {
			y.Max = float64(area.Animate("scale", float32(y.Max), chartDuration))
		}
		state := ui.Local(area, "inspect", func() chart.State { return chart.State{Selected: -1} })
		area.Children(func() {
			plot, err := chart.Composed(c, chart.CartesianOptions{
				Options: chart.Options{Label: p.title, Height: height, State: state},
				Series:  p.series, Curve: p.curve, XDomain: x, YDomain: y,
				XAxis: chart.Axis{Ticks: 3, Format: func(v float64) string { return end.Add(time.Duration(v * float64(time.Second))).Format("15:04:05") }},
				YAxis: chart.Axis{Ticks: 3, Format: p.format},
			})
			if err != nil {
				ui.Text(c, "图表数据暂不可用").TextColor(c.Theme().TextMuted)
				return
			}
			plot.Shrink(0)
		})
	})
}
