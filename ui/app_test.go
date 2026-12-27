package desktop

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestStalePeersAreNotShownAsOnline protects the evidence-backed connection view.
func TestStalePeersAreNotShownAsOnline(t *testing.T) {
	a := &App{page: "nodes", theme: ui.LightTheme(), profiles: []Profile{{ID: "test"}}, snapshot: Snapshot{Networks: map[string]*NetworkState{"test": {ObservedState: "Running", Peers: []Peer{{Hostname: "stale-peer-secret-marker"}}}}}}
	tt := ui.NewTester(a.view, 1180, 820)
	if tt.HasText("stale-peer-secret-marker") {
		t.Fatal("disconnected view presented stale peer as online")
	}
	a.connected = true
	tt.Frame()
	if !tt.HasText("stale-peer-secret-marker") {
		t.Fatal("connected view lost a peer from the current snapshot")
	}
}

// TestProfileNavigationDoesNotRecoverSecret protects the secret-write-only form.
func TestProfileNavigationDoesNotRecoverSecret(t *testing.T) {
	a := &App{secret: "previous-entry", importText: "network_secret = 'private'"}
	a.edit(Profile{ID: "profile-1", Name: "网络", HasSecret: true, Peers: []string{"tcp://192.0.2.1:11010"}})
	if a.secret != "" || a.importText != "" {
		t.Fatal("editor retained a previous secret")
	}
	if a.peerText != "tcp://192.0.2.1:11010" {
		t.Fatal("editor did not project safe fields")
	}
	if !a.draft.HasSecret {
		t.Fatal("editor lost secret-presence indicator")
	}
}

// TestSnapshotEmptyTimestamp decodes the stopped service's actual wire shape.
func TestSnapshotEmptyTimestamp(t *testing.T) {
	var s Snapshot
	if err := json.Unmarshal([]byte(`{"networks":{"test":{"observed_state":"Stopped","sampled_at":""}},"logs":[{"time":"2026-11-15T11:00:00Z","level":"info","message":"stopped"}]}`), &s); err != nil {
		t.Fatal(err)
	}
	if s.Networks["test"].ObservedState != "Stopped" || len(s.Logs) != 1 {
		t.Fatal("wire snapshot lost fields")
	}
}

// TestSecurityBlockHasActionableMessage avoids disguising the release-blocking RPC risk.
func TestSecurityBlockHasActionableMessage(t *testing.T) {
	got := friendlyError(errors.New("SECURITY_BLOCKED: unsafe local RPC"))
	if !strings.Contains(got, "RPC") || !strings.Contains(got, "生产启动已阻止") {
		t.Fatalf("wrong security explanation: %s", got)
	}
}

// TestPagesRenderWithoutService checks navigation, form keys and empty states without a native desktop.
func TestPagesRenderWithoutService(t *testing.T) {
	a := &App{page: "overview", theme: ui.LightTheme()}
	tt := ui.NewTester(a.view, 1180, 820)
	for _, label := range []string{"我的网络", "在线节点", "运行日志", "设置与关于", "连接概览"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	a.edit(Profile{DHCP: true})
	tt.Frame()
	if !tt.HasText("网络密钥") || !tt.HasText("保存配置") {
		t.Fatal("form did not render")
	}
}

func TestSaveExplainsDHCPConflict(t *testing.T) {
	a := &App{draft: Profile{Name: "test", NetworkName: "test", DHCP: true, IPv4: "10.144.50.1"}}
	a.save()
	if msg := a.validateDraft().ip; !a.submitted || a.busy || !strings.Contains(msg, "自动分配") || !strings.Contains(msg, "IPv4") {
		t.Fatal(msg)
	}
}

func TestPortableReopenEditor(t *testing.T) {
	a := peerExample()
	a.snapshot = Snapshot{}
	a.profiles[0].HasSecret = true
	a.profiles[0].IPv4 = "10.144.50.1"
	tt := ui.NewTester(a.view, 1180, 820)
	if !tt.HasText("连接网络") || !tt.HasText(a.profiles[0].Name) {
		t.Fatal(tt.Texts())
	}
	a.page = "networks"
	tt.Frame()
	if err := tt.Click("编辑配置"); err != nil {
		t.Fatal(err)
	}
	if !a.editing || a.secret != "" || !a.draft.HasSecret {
		t.Fatal("saved profile not editable")
	}
	if err := tt.Click("自动分配虚拟地址"); err != nil {
		t.Fatal(err)
	}
	if !a.draft.DHCP || a.draft.IPv4 != "" {
		t.Fatal("switch retained static address")
	}
	if err := tt.Click("自动分配虚拟地址"); err != nil || a.draft.IPv4 != "10.144.50.1" || a.dirty() {
		t.Fatal("manual IP was lost", err)
	}
}
