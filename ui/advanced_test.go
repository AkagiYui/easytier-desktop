package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestAdvancedDraft(t *testing.T) {
	a := peerExample()
	p := a.profiles[0]
	p.DHCP = true
	a.edit(p)
	tt := ui.NewTester(a.view, 900, 600)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
	click := func(s string) {
		t.Helper()
		if err := tt.Click(s); err != nil {
			t.Fatal(err, tt.Texts())
		}
		tt.Frame()
	}
	click("连接策略")
	if a.dirty() {
		t.Fatal("navigation marked dirty")
	}
	click("按需直连")
	click("UDP")
	click("延迟优先")
	a.advanced.mtu = "1450"
	click("路由与映射")
	click("共享本地子网")
	click("手动指定路由")
	a.advanced.proxies = "192.168.0.0/24"
	a.advanced.routes = "192.168.1.0/24"
	a.advanced.mapped = "udp://vpn.example.com:1190"
	click("基本配置")
	out := a.draft
	a.advanced.apply(&out)
	if !a.dirty() || a.validateDraft().first() != "" || !out.Flags.LazyP2P || !out.Flags.PreferUDP || !out.Flags.LatencyFirst || out.Flags.MTU != 1450 || !out.ManualRoutes || len(out.ProxyNetworks) != 1 || len(out.Routes) != 1 || len(out.MappedListeners) != 1 {
		t.Fatalf("%+v %+v", out, a.validateDraft())
	}
	a.edit(out)
	if a.dirty() || !a.advanced.share {
		t.Fatal("reopen")
	}
	a.advanced.mtu = "399"
	a.advanced.routes = "192.168.0.0/25"
	click("保存配置")
	if a.editorPage != strategyPage || a.busy {
		t.Fatal("MTU validation")
	}
	click("恢复默认策略")
	click("保存配置")
	if a.editorPage != routingPage || a.busy || a.validateDraft().proxies == "" {
		t.Fatal("route validation")
	}
	click("共享本地子网")
	click("手动指定路由")
	out = a.draft
	a.advanced.apply(&out)
	if len(out.ProxyNetworks) != 0 || len(out.Routes) != 0 || out.Flags.PreferUDP || out.Flags.MTU != 0 {
		t.Fatal("disabled options leaked")
	}
	if !a.dirty() {
		t.Fatal("unsaved state lost")
	}
}

func TestGatewayDraft(t *testing.T) {
	a := peerExample()
	p := a.profiles[0]
	p.DHCP = true
	a.edit(p)
	tt := ui.NewTester(a.view, 900, 600)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
	click := func(s string) {
		t.Helper()
		if err := tt.Click(s); err != nil {
			t.Fatal(err, tt.Texts())
		}
		tt.Frame()
	}
	click("本机代理")
	click("使用 1080")
	click("新增规则")
	click("UDP")
	d := &a.services
	if d.socks != "1080" || len(d.forwards) != 1 || d.forwards[0].protocol != "udp" {
		t.Fatal(d)
	}
	d.forwards[0].port = "8080"
	d.forwards[0].destination = "10.144.0.2:80"
	click("中转限速")
	click("只为指定网络中转")
	d.patterns = "office-*\nteam-01"
	d.receive = "12345"
	d.relay = "98765"
	click("基本配置")
	out := a.draft
	d.apply(&out)
	if !a.dirty() || a.validateDraft().first() != "" || out.SOCKS5Port != 1080 || out.Policy.Whitelist == nil || *out.Policy.Whitelist != "office-* team-01" || len(out.Forwards) != 1 {
		t.Fatal(d, a.validateDraft())
	}
	a.edit(out)
	if a.dirty() || d.relay != "98765" || d.receive != "12345" {
		t.Fatal("reopen")
	}
	d.receive = "-1"
	click("保存配置")
	if a.editorPage != trafficPage || a.busy {
		t.Fatal(a.validateDraft())
	}
	d.receive = "0"
	a.reviewGateway = true
	click("保存配置")
	if a.editorPage != gatewayPage || a.busy {
		t.Fatal("import needs confirmation")
	}
	click("移除")
	click("关闭代理")
	if a.validateDraft().first() != "" || !a.dirty() {
		t.Fatal(a.validateDraft())
	}
}
