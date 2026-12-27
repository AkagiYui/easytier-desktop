package desktop

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"easytier.desktop/internal/domain"
	"github.com/egoist/mygo/ui"
)

func multiExample() *App {
	a := statsExample()
	a.profiles = append(a.profiles, Profile{ID: "home", Name: "家庭网络", NetworkName: "home-net"}, Profile{ID: "other", Name: "测试环境", NetworkName: "lab"})
	office := a.snapshot.Networks["test"]
	home := *office
	home.Node.Hostname = "home-laptop"
	home.Node.InstanceID = "home-instance"
	home.Node.IPv4 = "10.127.0.1/24"
	home.Peers = []Peer{office.Peers[0]}
	home.Peers[0].Hostname = "living-room"
	home.Peers[0].IPv4 = "10.127.0.2"
	home.PeersTotal = 1
	home.Traffic.RX = 10000000000
	a.snapshot.Networks["home"] = &home
	for i := 1; i <= 50; i++ {
		stamp := a.lastContact.Add(time.Duration(i) * 2 * time.Second).Format(time.RFC3339Nano)
		office.SampledAt, home.SampledAt = stamp, stamp
		office.Traffic.RX += 1024 * uint64(200+i*25)
		home.Traffic.RX += 2048 * uint64(100+i)
		office.Traffic.TX += 2048 * 100
		home.Traffic.TX += 2048 * 100
		a.stats.track(a.snapshot)
	}
	return a
}

func TestOverviewHeader(t *testing.T) {
	a := multiExample()
	// Render only the main area. The sidebar keeps both navigation labels.
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).FillWidth().Children(func() { a.topbar(c); a.overview(c) })
	}, 1180, 820)
	check := func(title string) {
		t.Helper()
		tt.Frame()
		heading, ok := tt.Find(title)
		if !ok || heading.Y >= 62 {
			t.Fatalf("overview title %q missing from topbar", title)
		}
		if tt.HasText("连接概览") || tt.HasText("我的网络") {
			t.Fatal("redundant heading or navigation in overview")
		}
		count := 0
		for _, text := range tt.Texts() {
			if text == title {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("%q appears %d times", title, count)
		}
	}
	check("2 个网络运行中")
	a.scope = "home"
	check("2 个网络运行中")
	a.snapshot.Networks["test"].ObservedState = "Starting"
	check("1 个网络运行中")
	a.snapshot.Networks["test"].ObservedState = "Stopped"
	check("1 个网络运行中")
	a.snapshot.Networks["home"].ObservedState = "Stopped"
	check("暂无网络运行")
	a.snapshot.Networks["home"].ObservedState = "Running"
	a.connected = false
	tt.Frame()
	if tt.HasText("1 个网络运行中") {
		t.Fatal("stale count while disconnected")
	}
}

func TestMultiOverview(t *testing.T) {
	for _, width := range []int{1180, 520, 900} {
		a := multiExample()
		tt := ui.NewTester(a.view, width, 860)
		tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
		tt.Frame()
		if dir := os.Getenv("ET_PREVIEW_DIR"); dir != "" {
			f, err := os.Create(filepath.Join(dir, fmt.Sprintf("multi-%d.png", width)))
			if err != nil {
				t.Fatal(err)
			}
			if err = png.Encode(f, tt.Image()); err != nil {
				t.Fatal(err)
			}
			f.Close()
		}
		for _, label := range []string{"全部网络", "2 个网络运行中", "家庭网络", "10.127.0.1", "在线对端 7", "网络统计", "875 KB/s"} {
			if !tt.HasText(label) {
				t.Fatal(width, "missing", label)
			}
		}
		if tt.HasText("office-nas") || tt.HasText("living-room") || tt.HasText("设备 / Peer ID") {
			t.Fatal("peer table still present")
		}
		for _, link := range []struct{ label, scope string }{{"在线对端 7", ""}, {"1 个对端", "home"}} {
			if err := tt.Click(link.label); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if a.page != "nodes" || a.scope != link.scope || !tt.HasText("living-room") || tt.HasText("office-nas") != (link.scope == "") {
				t.Fatal("incorrect overview link", link, width)
			}
			a.page = "overview"
			a.scope = ""
			tt.Frame()
		}
		if !strings.Contains(a.trayStatus(), "在线对端 7") {
			t.Fatal(a.trayStatus())
		}
		if err := tt.Click("家庭网络"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a.scope != "home" || tt.HasText("office-nas") || tt.HasText("living-room") || !tt.HasText("150 KB/s") {
			t.Fatal(width, "wrong scope", a.scope)
		}
		a.peerFilter = "stale"
		if err := tt.Click("在线对端"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a.page != "nodes" || a.scope != "home" || a.peerFilter != "" {
			t.Fatal("lost peer link scope", width, a.scope)
		}
		if !tt.HasText("living-room") || tt.HasText("office-nas") {
			t.Fatal("node scope lost")
		}
		if err := tt.Click("全部网络"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !tt.HasText("living-room") || !tt.HasText("office-nas") {
			t.Fatal("duplicate peer identity lost")
		}
		a.peerFilter = "家庭网络"
		tt.Frame()
		if tt.HasText("office-nas") || !tt.HasText("living-room") {
			t.Fatal("network search")
		}
		a.page = "networks"
		tt.Frame()
		if !tt.HasText("连接") || !tt.HasText("断开网络") {
			t.Fatal("inactive network actions missing")
		}
		a.draft = a.profiles[1]
		if !a.editingActive() {
			t.Fatal("second profile not live")
		}
		a.snapshot.Networks["test"].ObservedState = "Stopped"
		a.stats.track(a.snapshot)
		a.page = "overview"
		tt.Frame()
		if tt.HasText("全部网络") || tt.HasText("office-nas") || tt.HasText("living-room") || len(a.stats.histories["home"].samples) != 50 || a.stats.histories["test"] != nil {
			t.Fatal("network history not independent")
		}
	}
}

func TestAggregateDoesNotRewritePastSamples(t *testing.T) {
	a := multiExample()
	h := a.stats.histories[""]
	last := func() metricSample { return h.samples[len(h.samples)-1] }
	previous := last()
	a.snapshot.Networks["test"].SampledAt = ""
	a.stats.track(a.snapshot)
	if last() != previous {
		t.Fatal("missing reading changed earlier total")
	}
	a.snapshot.Networks["test"].ObservedState = "Stopped"
	a.stats.track(a.snapshot)
	if last() != previous {
		t.Fatal("stop changed earlier total")
	}
	if a.defaultListenerPort() != 11011 {
		t.Fatal("suggested an occupied listener")
	}
}

func TestNetworkCards(t *testing.T) {
	for _, width := range []int{minWindowWidth, 900, 1240} {
		a := multiExample()
		a.page = "networks"
		a.profiles[0].Revision = 5
		a.snapshot.Networks["home"].ConfigPending = true
		tt := ui.NewTester(a.view, width, 1000)
		tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
		tt.Frame()
		for _, label := range []string{"当前选择", "选择", "修订 5"} {
			if tt.HasText(label) {
				t.Errorf("obsolete card control %q", label)
			}
		}
		for _, pair := range [][2]string{{a.profiles[0].Name, "网络运行中"}, {"家庭网络", "配置待生效"}, {"测试环境", "已保存"}} {
			name, ok := tt.Find(pair[0])
			chip, found := tt.Find(pair[1])
			diff := name.Y + name.H/2 - chip.Y - chip.H/2
			if !ok || !found || diff < -2 || diff > 2 || chip.X+chip.W > float32(width) {
				t.Errorf("%d: misaligned %v: %+v %+v", width, pair, name, chip)
			}
		}
		reconnect, ok := tt.Find("重新连接")
		apply, found := tt.Find("应用并重启")
		if !ok || !found || reconnect.Y >= apply.Y {
			t.Fatal("incorrect per-network actions")
		}
		a.snapshot.Networks["home"].ObservedState = "Stopped"
		a.snapshot.Networks["test"].ObservedState = "Starting"
		tt.Frame()
		if tt.HasText("应用并重启") || tt.HasText("配置待生效") || tt.HasText("重新连接") {
			t.Fatal("restart action on non-running network")
		}
	}
}

func TestNetworkCardDeleteTarget(t *testing.T) {
	a := multiExample()
	a.snapshot.Networks = nil
	a.scope = "home"
	tt := ui.NewTester(a.view, 1180, 900)
	if !tt.HasText("已保存 3 个网络") || tt.HasText("连接网络") || a.scope != "" {
		t.Fatal("idle overview picked an arbitrary network")
	}
	if err := tt.Click("前往连接"); err != nil || a.page != "networks" {
		t.Fatal("idle overview did not open the network list", err)
	}
	tt.Frame()
	if err := tt.Click("删除"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.deleting.id != a.profiles[0].ID || !tt.HasText("确认删除") {
		t.Fatal("missing confirmation for requested profile")
	}
	a.profiles[0].Revision++
	tt.Frame()
	if tt.HasText("确认删除") {
		t.Fatal("stale confirmation after external save")
	}
}

func TestNetworkCardDetails(t *testing.T) {
	for _, width := range []int{minWindowWidth, 720, 900, 1240} {
		a := multiExample()
		a.page = "networks"
		p := &a.profiles[0]
		p.Hostname = "Studio-PC"
		tt := ui.NewTester(a.view, width, 900)
		tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
		tt.Frame()
		next, ok := tt.Find("家庭网络")
		if !ok {
			t.Fatal("missing reference card")
		}
		check := func(labels ...string) {
			t.Helper()
			tt.Frame()
			if r, found := tt.Find("家庭网络"); !found || r.Y != next.Y {
				t.Fatalf("width %d: service details changed card height", width)
			}
			info, found := tt.Find(p.NetworkName + "  ·  " + p.Hostname)
			if !found {
				t.Fatal("missing network identity")
			}
			right := info.X + info.W
			for _, label := range labels {
				r, found := tt.Find(label)
				dy := r.Y + r.H/2 - info.Y - info.H/2
				if !found || dy < -2 || dy > 2 || r.X < right-1 || r.X+r.W > float32(width) {
					t.Errorf("%d: %q out of line or overlapping, identity %+v, detail %+v", width, label, info, r)
				}
				right = r.X + r.W
			}
		}
		p.ProxyNetworks = []string{"192.168.50.0/24"}
		check("共享子网  192.168.50.0/24")
		p.ProxyNetworks = nil
		p.SOCKS5Port = 1080
		check("SOCKS5  127.0.0.1:1080")
		p.ProxyNetworks = []string{"192.168.50.0/24", "172.16.20.0/24"}
		p.Forwards = make([]domain.PortForward, 3)
		socks := "SOCKS5  127.0.0.1:1080"
		if width == minWindowWidth {
			socks = "SOCKS5 1080"
		}
		check("2 个子网", socks, "转发 3 条")
	}
}
