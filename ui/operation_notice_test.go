package desktop

import (
	"errors"
	"github.com/egoist/mygo/ui"
	"testing"
)

// TestTerminalResultReplacesOnlyItsOwnSubmissionNotice preserves unrelated and newer feedback.
func TestTerminalResultReplacesOnlyItsOwnSubmissionNotice(t *testing.T) {
	for _, status := range []string{"Succeeded", "Failed", "Interrupted"} {
		a := &App{operation: Operation{ID: "current"}, notice: operationSubmittedNotice}
		a.acceptOperation(Operation{ID: "current", Status: status})
		if a.notice != "" {
			t.Fatalf("terminal %s retained pending notice", status)
		}
	}
	for _, tc := range []struct{ notice, id, status string }{{"配置已保存", "current", "Succeeded"}, {operationSubmittedNotice, "old", "Succeeded"}, {operationSubmittedNotice, "current", "Running"}} {
		a := &App{operation: Operation{ID: "current"}, notice: tc.notice}
		a.acceptOperation(Operation{ID: tc.id, Status: tc.status})
		if a.notice != tc.notice {
			t.Fatal("cleared unrelated or still-pending notice")
		}
	}
}

// TestAboutDistinguishesHarnessFromInstalledService prevents claiming a system installation in test mode.
func TestAboutDistinguishesHarnessFromInstalledService(t *testing.T) {
	for _, isTest := range []bool{false, true} {
		a := &App{test: isTest, page: "settings", theme: appearanceTheme("light", false)}
		tt := ui.NewTester(a.view, 1180, 1400)
		if tt.HasText("独立 Helper 系统服务") == isTest {
			t.Fatal("incorrect installed-service claim")
		}
		if tt.HasText("独立 Helper · no-TUN 测试进程") != isTest {
			t.Fatal("test harness mode not identified")
		}
	}
}

func TestPortableWindowDescribesSessionLifetime(t *testing.T) {
	a := &App{portable: true, connected: true, page: "settings", theme: appearanceTheme("light", false)}
	tt := ui.NewTester(a.view, 1180, 820)
	if !tt.HasText(portablePlatform()+" 便携版") || !tt.HasText("退出后断网，保留配置") || tt.HasText("开机自动连接") || tt.HasText("独立 Helper 系统服务") {
		t.Fatal("portable settings describe an installed service or omit the session lifetime")
	}
	a.page = "overview"
	a.operation = Operation{ID: "pending", Status: "Running"}
	tt.Frame()
	if tt.HasText("关闭窗口后，网络继续运行") || !tt.HasText("配置和密钥加密保存在本机，确认退出后会断网。") {
		t.Fatal("incorrect portable overview")
	}
}

func TestPortableHelperFailureEndsWaitingState(t *testing.T) {
	err := errors.New("HELPER_UNAVAILABLE: PORTABLE_HELPER_EXITED")
	a := &App{portable: true, page: "overview", connectionStatus: connectionKind(err), connectionProblem: friendlyError(err), theme: appearanceTheme("light", false)}
	tt := ui.NewTester(a.view, 1180, 820)
	if !tt.HasText("便携版网络进程已退出") || tt.HasText("等待便携版网络进程") || tt.HasText("正在准备网络组件") {
		t.Fatal("helper exit was still shown as startup")
	}
}
