package desktop

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestPortableTrayIcon(t *testing.T) {
	data, err := portableIcon()
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil || img.Bounds().Dx() != 48 || img.Bounds().Dy() != 48 {
		t.Fatal("invalid icon", err)
	}
	_, _, _, alpha := img.At(0, 0).RGBA()
	if alpha != 0 {
		t.Error("expected transparent corner")
	}
	if dir := os.Getenv("ET_PREVIEW_DIR"); dir != "" {
		if err := os.WriteFile(filepath.Join(dir, "tray.png"), data, 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPortableTrayState(t *testing.T) {
	a := peerExample()
	a.tray = new(mygo.Tray)
	a.windowsCaption = !macPortable
	tt := ui.NewTester(a.view, 900, 600)
	if macPortable {
		if tt.HasText(trayLabel) || tt.HasText("收起到菜单栏") || !tt.HasText("关窗保持连接，退出则断网") {
			t.Fatal(tt.Texts())
		}
	} else if !tt.HasText(trayLabel) || !tt.HasText("收起保持连接，退出则断网") {
		t.Fatal(tt.Texts())
	}
	if !strings.Contains(a.trayStatus(), "在线对端 6") {
		t.Fatal(a.trayStatus())
	}
	actions := map[string]*mygo.MenuItem{}
	for _, item := range a.trayMenu().Items() {
		actions[item.Label] = item
	}
	for _, name := range []string{"显示主窗口", "在线节点", "断开 · 开发组内网", "退出并断网"} {
		if actions[name] == nil || actions[name].Click == nil {
			t.Fatal(name)
		}
	}
	a.connected = false
	a.connectionStatus = "exited"
	actions["断开 · 开发组内网"].Click(nil, nil)
	if a.busy || a.trayStatus() != "网络进程已退出" {
		t.Fatal("stale tray state")
	}
	for _, item := range a.trayMenu().Items() {
		if item.Label == "断开 · 开发组内网" {
			t.Fatal("stale menu action")
		}
	}
}
