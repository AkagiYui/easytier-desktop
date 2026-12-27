package desktop

import (
	"errors"
	"testing"

	"easytier.desktop/internal/version"
	"github.com/egoist/mygo/ui"
)

func TestIndependentOperationNotices(t *testing.T) {
	a := multiExample()
	a.notice = "配置已保存"
	a.snapshot.Operations = map[string]Operation{
		"test": {ID: "a", Method: "StartNetwork", Status: "Failed"},
		"home": {ID: "b", Method: "RestartNetwork", Status: "Running"},
	}
	tt := ui.NewTester(a.view, 1180, 820)
	if !tt.HasText("开发组内网 · 启动网络失败") || !tt.HasText("家庭网络 · 重新连接正在执行") {
		t.Fatal("operation status mixed")
	}
	a.snapshot.Operations["home"] = Operation{ID: "b", Status: "Succeeded"}
	tt.Frame()
	if !tt.HasText("配置已保存") || !tt.HasText("开发组内网 · 启动网络失败") || tt.HasText("家庭网络 · 重新连接正在执行") {
		t.Fatal("unrelated feedback cleared")
	}
}

func TestDiagnosticsExportOnlyInSettings(t *testing.T) {

	a := &App{connected: true, page: "logs", theme: appearanceTheme("light", false)}
	a.snapshot.Logs = []LogEntry{{Message: "连接成功"}, {Message: "重新采样"}}
	a.snapshot.LogPersistenceError = "disk full"
	a.logFilter = "采样"
	tt := ui.NewTester(a.view, 900, 1200)
	if _, ok := tt.Find("导出安全诊断"); ok || !tt.HasText("「设置与关于」") || !tt.HasText("重新采样") || tt.HasText("连接成功") {
		t.Fatal("unexpected log actions, guidance or filter results", tt.Texts())
	}
	a.page = "settings"
	tt.Frame()
	if _, ok := tt.Find("导出安全诊断"); !ok {
		t.Fatal("missing diagnostics export in settings")
	}
}

func TestDesktopWindowDescribesSessionLifetime(t *testing.T) {
	a := &App{connected: true, page: "settings", theme: appearanceTheme("light", false)}
	tt := ui.NewTester(a.view, 1180, 820)
	for _, label := range []string{"v" + version.Desktop, "桌面端版本", version.Desktop, "EasyTier 版本", version.Core} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("missing version before first sync: %s", label)
		}
	}
	if !tt.HasText("EasyTier Desktop · "+desktopPlatform()) || !tt.HasText("确认退出后断开所有网络") || tt.HasText("退出后断网，保留配置") || tt.HasText("开机自动连接") || tt.HasText("独立 Helper 系统服务") {
		t.Fatal("desktop settings describe an installed service or omit the session lifetime")
	}
	a.page = "overview"
	a.profiles = []Profile{{ID: "p", Name: "demo"}}
	a.snapshot.Operations = map[string]Operation{"p": {ID: "pending", Status: "Running"}}
	tt.Frame()
	if tt.HasText("关闭窗口后，网络继续运行") || !tt.HasText("配置和密钥加密保存在本机，确认退出后会断网。") {
		t.Fatal("incorrect desktop overview")
	}
}

func TestDesktopNetworkProcessFailureEndsWaitingState(t *testing.T) {
	err := errors.New("HELPER_UNAVAILABLE: HELPER_EXITED")
	a := &App{page: "overview", connectionStatus: connectionKind(err), connectionProblem: friendlyError(err), theme: appearanceTheme("light", false)}
	tt := ui.NewTester(a.view, 1180, 820)
	if !tt.HasText("网络进程已退出") || tt.HasText("等待网络进程启动") || tt.HasText("正在准备网络组件") {
		t.Fatal("helper exit was still shown as startup")
	}
}
