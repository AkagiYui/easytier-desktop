package desktop

import (
	"github.com/egoist/mygo/ui"
	"testing"
)

func TestFeatureEditor(t *testing.T) {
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
	click("网络服务")
	if a.dirty() {
		t.Fatal("navigation changed settings")
	}
	click("启用 Magic DNS")
	click("添加区域")
	z := &a.features.zones[0]
	z.origin = "lab.test"
	z.records[0].name = "nas"
	z.records[0].value = "10.0.0.9"
	click("访问控制 ACL")
	click("添加规则链")
	click("添加规则")
	click("添加组")
	a.features.groups[0] = groupDraft{name: "staff", secret: "dummy"}
	a.features.members = "staff"
	r := &a.features.chains[0].rules[0]
	r.rule.Protocol = 1
	r.ports = "22, 80"
	r.srcGroups = "staff"
	click("WireGuard 门户")
	click("WireGuard VPN 门户")
	click("添加客户端")
	a.features.clients[0] = clientDraft{name: "phone", ip: "10.0.0.2/24", groups: "staff"}
	click("出口节点")
	click("允许本机作为出口节点")
	click("使用其他出口节点")
	a.features.nodes = "10.0.0.3"
	click("连接策略")
	click("启用多线程")
	if !a.draft.Flags.SingleThread {
		t.Fatal("thread toggle")
	}
	click("启用多线程")
	a.advanced.threads = "4"
	if msg := a.validateDraft().first(); msg != "" {
		t.Fatal(msg)
	}
	out := a.draft
	a.features.apply(&out, a.original)
	a.advanced.apply(&out)
	f := out.Features
	if !a.dirty() || !f.AcceptDNS || !f.ExitNode || len(f.ExitNodes) != 1 || !f.Portal.Enabled || len(f.Portal.Clients) != 1 || len(f.Chains[0].Rules[0].Ports) != 2 || out.Flags.ThreadCount != 4 {
		t.Fatal("missing settings")
	}
	a.edit(out)
	if a.dirty() || a.features.groups[0].secret != "" || a.validateDraft().first() != "" {
		t.Fatal("reopen")
	}
	a.advanced.threads = "1"
	if a.validateDraft().page() != strategyPage {
		t.Fatal("invalid count")
	}
	a.advanced.threads = ""
	a.features.clients[0].ip = "10.0.0.0/24"
	click("保存配置")
	if a.featureTab != portalTab || a.editorPage != featuresPage {
		t.Fatal("invalid portal address")
	}
}
