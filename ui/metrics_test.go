package desktop

import (
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestMetricHistory(t *testing.T) {
	var h metricHistory
	id := "test"
	s := peerExample().state("test")
	s.Peers = []Peer{{Loss: "0.0%", LatencyKnown: true, Route: "p2p"}, {Latency: 20, Loss: "2.0%", Route: "p2p"}, {Route: "relay(2)", Loss: "0.0%"}}
	s.PeersTotal = 3
	s.Node.InstanceID = "A"
	start := time.Now()
	add := func(d time.Duration) metricSample {
		s.SampledAt = start.Add(d).Format(time.RFC3339Nano)
		h.record(id, "epoch", s)
		return h.samples[len(h.samples)-1]
	}
	first := add(0)
	if !math.IsNaN(first.receive) || first.latency != 10 || first.loss != 1 || first.online != 3 || first.direct != 2 {
		t.Fatal(first)
	}
	add(0)
	add(-time.Second)
	if len(h.samples) != 1 {
		t.Fatal("duplicate/out-of-order sample accepted")
	}
	s.Traffic.RX += 5000
	s.Traffic.TX += 2500
	m := add(2500 * time.Millisecond)
	if m.receive != 2000 || m.send != 1000 {
		t.Fatal(m)
	}
	s.Traffic.RX = 1
	s.Peers = nil
	s.PeersTotal = 0
	m = add(12500 * time.Millisecond)
	if !math.IsNaN(m.receive) || m.send != 0 || !math.IsNaN(m.latency) || !math.IsNaN(m.loss) {
		t.Fatal(m)
	}
	s.SampledAt = ""
	h.record(id, "epoch", s)
	m = add(15 * time.Second)
	if !math.IsNaN(m.send) || !math.IsNaN(h.samples[len(h.samples)-2].online) {
		t.Fatal("interpolated missing data")
	}
	s.Node.InstanceID = "B"
	m = add(16 * time.Second)
	if len(h.samples) != 1 || !math.IsNaN(m.receive) {
		t.Fatal("mixed instances")
	}
	for i := 17; i <= 1200; i++ {
		add(time.Duration(i) * time.Second)
	}
	if len(h.samples) > 512 || len(h.recent(time.Minute)) != 61 {
		t.Fatal("retention")
	}
	id = "new"
	add(1201 * time.Second)
	if len(h.samples) != 1 {
		t.Fatal("mixed profiles")
	}
	s.ObservedState = "Stopped"
	h.record(id, "epoch", s)
	if len(h.samples) != 0 {
		t.Fatal("stale samples")
	}
}

// Exercise the actual native charts using deterministic synthetic measurements.
func statsExample() *App {
	a := peerExample()
	s := a.snapshot.Networks["test"]
	s.Node.InstanceID = "demo"
	s.Traffic.RX, s.Traffic.TX = 0, 0
	peers := s.Peers
	for i := 0; i <= 150; i++ {
		x := float64(i)
		s.SampledAt = a.lastContact.Add(time.Duration(i-150) * 2 * time.Second).Format(time.RFC3339Nano)
		s.Traffic.RX += uint64((4.1 + 1.3*math.Sin(x/9) + .5*math.Cos(x/2) + 2*math.Cos(x/17)) * 1024 * 1024)
		s.Traffic.TX += uint64((1.3 + .8*math.Cos(x/7) + .36*math.Sin(x)) * 1024 * 1024)
		n := 6
		if i < 34 || i > 80 && i < 95 {
			n = 4
		} else if i < 56 || i > 123 && i < 139 {
			n = 5
		}
		s.Peers, s.PeersTotal = peers[:n], n
		for j := range s.Peers {
			s.Peers[j].Latency = 7 + float64(j)*2 + 4*math.Sin(x/11) + 2*math.Cos(x/3) + 25*math.Exp(-math.Pow((x-86)/6, 2))
			s.Peers[j].Loss = fmt.Sprintf("%.1f%%", math.Max(0, math.Sin(x/7)-.65)*2+2.5*math.Exp(-math.Pow((x-86)/4, 2)))
		}
		a.stats.track(a.snapshot)
	}
	return a
}

func savePreview(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if dir := os.Getenv("ET_PREVIEW_DIR"); dir != "" {
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		if err = png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
}

func TestStatisticsViews(t *testing.T) {
	for _, tc := range []struct {
		width, height int
		mode          string
	}{{1180, 820, "light"}, {520, 460, "dark"}, {900, 600, "light"}, {1180, 820, "dark"}} {
		a := statsExample()
		a.theme = appearanceTheme(tc.mode, false)
		tt := ui.NewTester(a.view, tc.width, tc.height)
		tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
		tt.Frame()
		savePreview(t, tt, fmt.Sprintf("%s-%d-%s", a.page, tc.width, tc.mode))
		if a.page != "overview" || tt.HasText("统计图表") || !tt.HasText("网络统计") || tt.HasText("office-nas") {
			t.Fatal("expected charts without a peer table or standalone navigation", tt.Texts())
		}
		for _, label := range []string{"收发速率", "节点数量", "在线对端", "节点延迟", "节点丢包率", "直连", "平均"} {
			if !tt.HasText(label) {
				t.Fatal(tc.width, label, tt.Texts())
			}
		}
		if tc.height >= 600 {
			header, ok := tt.Find("收发速率")
			if !ok {
				t.Fatal("missing chart header")
			}
			next := "节点延迟"
			if tc.width == 900 {
				next = "节点数量"
			}
			before, ok := tt.Find(next)
			if !ok {
				t.Fatal("missing next row")
			}
			tt.Move(header.X+210, header.Y+90)
			tt.Frame()
			if !tt.HasText("收发速率读数") || tt.HasText("接收:") || tt.HasText("发送:") {
				t.Fatal("hover lacks paired readings", tt.Texts())
			}
			if after, _ := tt.Find(next); before != after {
				t.Fatalf("hover shifted row: %v -> %v", before, after)
			}
			savePreview(t, tt, fmt.Sprintf("hover-%d-%s", tc.width, tc.mode))
			tt.Move(220, 55)
			tt.Frame()
			if tt.HasText("收发速率读数") {
				t.Fatal("hover did not clear")
			}
		}
		if err := tt.Click("1 分钟"); err != nil || a.stats.window != time.Minute {
			t.Fatal("window", err)
		}
		if err := tt.Click("15 分钟"); err != nil || a.stats.window != 15*time.Minute {
			t.Fatal("window", err)
		}
		if tt.HasText("展开图表") || tt.HasText("收起") || tt.HasText("配置中的地址") || !tt.HasText("节点延迟") {
			t.Fatal("unexpected overview controls")
		}
		a.connected = false
		tt.Frame()
		if tt.HasText("1 分钟") || tt.HasText("网络统计") {
			t.Fatal("stale chart")
		}
	}
}

func TestPartialAndIdleMetrics(t *testing.T) {
	s := peerExample().state("test")
	s.PeersTruncated = true
	s.PeersTotal = 317
	m := summarize(s, time.Now())
	if !m.partial || !math.IsNaN(m.direct) || m.online != 317 {
		t.Fatal("partial snapshot", m)
	}
	s.Peers = nil
	s.PeersTruncated = false
	s.PeersTotal = 0
	a := peerExample()
	a.snapshot.Networks["test"] = &s
	a.stats.track(a.snapshot)
	tt := ui.NewTester(a.view, 1180, 820)
	if !tt.HasText("等待下一次采样") || !tt.HasText("暂无可用的节点数据") {
		t.Fatal(tt.Texts())
	}
	s.SampledAt = a.lastContact.Add(2 * time.Second).Format(time.RFC3339Nano)
	a.stats.track(a.snapshot)
	tt.Frame()
	if !tt.HasText("0 B/s") || tt.HasText("图表数据暂不可用") {
		t.Fatal(tt.Texts())
	}
	for v, want := range map[float64]string{0: "0 B/s", 1024: "1 KB/s", 1.5 * 1024 * 1024: "1.5 MB/s", math.NaN(): "—"} {
		if rateLabel(v) != want {
			t.Fatalf("rate %f = %s", v, rateLabel(v))
		}
	}
}

func TestChartSweep(t *testing.T) {
	now := time.Unix(100, 0)
	points := make([]metricSample, 4)
	for i := range points {
		points[i].at = now.Add(time.Duration(i) * 2 * time.Second)
	}
	var sweep chartSweep
	if _, x := sweep.frame(points[:3], now, false); x != nil {
		t.Fatal("animated initial view")
	}
	p, x := sweep.frame(points[1:], now, false)
	if len(p) != 4 || x == nil || x.Min != -6 || x.Max != -2 {
		t.Fatal("lost outgoing point", x)
	}
	_, x = sweep.frame(points[1:], now.Add(chartDuration/2), false)
	if x == nil || x.Max <= -1 || x.Max >= 0 || x.Max-x.Min != 4 {
		t.Fatal("expected eased movement", x)
	}
	p, x = sweep.frame(points[1:], now.Add(chartDuration), false)
	if x != nil || len(p) != 3 {
		t.Fatal("did not settle")
	}
	sweep = chartSweep{}
	sweep.frame(points[:3], now, false)
	if _, x = sweep.frame(points[1:], now, true); x != nil {
		t.Fatal("ignores reduced motion")
	}
}

func TestChartMotion(t *testing.T) {
	a := statsExample()
	tt := ui.NewTester(a.view, 1180, 820)
	tt.SetPreferences(ui.Preferences{TextScale: 1})
	tt.Frame()
	reading := func() string {
		texts := tt.Texts()
		for i, text := range texts {
			if text == "接收" && i+1 < len(texts) {
				return texts[i+1]
			}
		}
		t.Fatal("missing reading")
		return ""
	}
	start := reading()
	s := a.snapshot.Networks["test"]
	s.SampledAt = a.lastContact.Add(2 * time.Second).Format(time.RFC3339Nano)
	s.Traffic.RX += 16 << 20
	a.stats.track(a.snapshot)
	tt.Frame()
	tt.Advance(chartDuration / 2)
	tt.Frame()
	mid := reading()
	savePreview(t, tt, "chart-motion")
	tt.Advance(chartDuration)
	tt.Frame()
	if end := reading(); end != "8 MB/s" || mid == start || mid == end || tt.HasText("图表数据暂不可用") {
		t.Fatal(start, mid, end)
	}
}

func TestPlotTooltip(t *testing.T) {
	for _, tc := range []struct {
		width int
		scale float32
	}{{520, 1}, {520, 1.25}, {1180, 1}} {
		width := tc.width
		a := statsExample()
		tt := ui.NewTester(a.view, width, 1600)
		if width == 520 {
			tt.SetTitleBar(ui.TitleBar{Height: 40, Left: 84, Bottom: 27})
		}
		tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: tc.scale})
		tt.Frame()
		for _, title := range []string{"收发速率", "节点数量", "节点延迟", "节点丢包率"} {
			plot, ok := tt.Find(title + "图表")
			if !ok || plot.W < 1 || plot.H < 1 {
				t.Fatal("missing plot", title, plot)
			}
			for _, pos := range []float32{.02, .5, .98} {
				x, y := plot.X+plot.W*pos, plot.Y+plot.H*pos
				tt.Move(x, y)
				tt.Frame()
				tip, ok := tt.Find(title + "读数")
				if width == 520 && tc.scale > 1 && pos == .5 && title == "收发速率" {
					savePreview(t, tt, "large-text")
				}
				if !ok || tip.X < plot.X-1 || tip.Y < plot.Y-1 || tip.X+tip.W > plot.X+plot.W+1 || tip.Y+tip.H > plot.Y+plot.H+1 || (tip.X <= x && x <= tip.X+tip.W) {
					t.Fatalf("%d %s: tooltip %v, plot %v, pointer %v,%v", width, title, tip, plot, x, y)
				}
				if after, _ := tt.Find(title + "图表"); after != plot {
					t.Fatalf("plot shifted %v -> %v", plot, after)
				}
			}
			tt.Move(1, 1)
			tt.Frame()
			if tt.HasText(title + "读数") {
				t.Fatal("leftover tooltip", title)
			}
		}
	}
}

func TestPlotKeyboard(t *testing.T) {
	tt := ui.NewTester(statsExample().view, 1180, 820)
	tt.Frame()
	const label = "收发速率图表"
	r, _ := tt.Find(label)
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
	if !tt.Focused(label) {
		t.Fatal("plot did not take focus")
	}
	tt.Key(0, ui.KeyEnd)
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("10:26:42") {
		t.Fatal("missing previous sample", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if tt.HasText("收发速率读数") {
		t.Fatal("Escape did not dismiss tooltip")
	}
}
