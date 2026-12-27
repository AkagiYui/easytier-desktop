package desktop

import (
	"github.com/egoist/mygo/ui"
	"strings"
	"testing"
)

func TestDiscardDraft(t *testing.T) {
	a := peerExample()
	a.edit(a.profiles[0])
	tt := ui.NewTester(a.view, 900, 600)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	if tt.HasText("新建网络") || tt.HasText("导入 TOML") || !tt.HasText("保存并重连") {
		t.Fatal(tt.Texts())
	}
	click("取消")
	if a.editing || a.confirmDiscard {
		t.Fatal("unchanged profile should close directly")
	}
	click("编辑配置")
	a.secret = "dummy-test"
	tt.Frame()
	click("运行日志")
	click("我的网络")
	if !a.dirty() || a.secret != "dummy-test" {
		t.Fatal("navigation lost draft")
	}
	click("取消")
	if !a.confirmDiscard || !tt.HasText("放弃修改") {
		t.Fatal(tt.Texts())
	}
	click("继续编辑")
	if a.confirmDiscard || !a.dirty() {
		t.Fatal("draft discarded")
	}
	click("取消")
	click("放弃修改")
	if a.editing || a.secret != "" || a.dirty() || a.confirmDiscard {
		t.Fatal("draft retained")
	}
}

func TestExitCancelPreservesDraft(t *testing.T) {
	a := peerExample()
	a.edit(a.profiles[0])
	a.draft.Hostname = "edited"
	tt := ui.NewTester(a.view, 900, 600)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
	a.confirmExit = true
	tt.Frame()
	if !tt.HasText("确认退出") || !strings.Contains(strings.Join(tt.Texts(), ""), "未保存的修改将丢失") || !tt.Focused("取消") {
		t.Fatal(tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.confirmExit || a.exitApproved || !a.dirty() || a.draft.Hostname != "edited" {
		t.Fatal("exit cancellation failed")
	}
	a.confirmExit = true
	a.busy = true
	tt.Frame()
	_ = tt.Click("确认退出")
	if !a.confirmExit || a.exitApproved {
		t.Fatal("quit during save")
	}
}

func TestInlineValidation(t *testing.T) {
	a := peerExample()
	a.edit(a.profiles[0])
	a.draft.IPv4 = "10.1.2.300"
	a.peerText = "tcp://peer:11010\n\n  udp://example:70000"
	a.listenText = "tcp://example:1"
	a.save()
	issues := a.validateDraft()
	if issues.ip == "" || !strings.Contains(issues.peers, "第 3 行") || issues.listeners == "" || a.busy {
		t.Fatal(issues)
	}
	tt := ui.NewTester(a.view, 1180, 820)
	if !tt.HasText(issues.peers) || !tt.HasText(issues.ip) {
		t.Fatal(tt.Texts())
	}
	a.peerText = "tcp://peer:11010"
	a.listenText = "udp://0.0.0.0:11010"
	a.draft.IPv4 = "10.1.2.30"
	tt.Frame()
	if a.validateDraft().first() != "" || tt.HasText(issues.peers) || tt.HasText(issues.ip) {
		t.Fatal("stale errors")
	}
}
