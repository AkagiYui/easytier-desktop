package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type testLogin struct {
	enabled bool
	err     error
}

func (l *testLogin) OpenAtLogin() bool { return l.enabled }
func (l *testLogin) SetOpenAtLogin(on bool) error {
	if l.err == nil {
		l.enabled = on
	}
	return l.err
}

func TestStartupSettings(t *testing.T) {
	dir := t.TempDir()
	login := &testLogin{}
	a := peerExample()
	a.page, a.preferenceDir, a.login = "settings", dir, login
	a.tray = new(mygo.Tray)
	a.windowsCaption = true
	if p, err := loadStartup(dir); err != nil || p.Hidden {
		t.Fatal("startup should be visible by default")
	}
	tt := ui.NewTester(a.view, 1120, 850)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
	click := func(s string) {
		t.Helper()
		if err := tt.Click(s); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	click("启动时隐藏主窗口")
	if p, err := loadStartup(dir); err != nil || !p.Hidden || !a.startup.Hidden || login.enabled {
		t.Fatal("tray preference not saved separately", err)
	}
	click("登录后自动启动")
	if !login.enabled || !a.openAtLogin || !a.startup.Hidden {
		t.Fatal("login toggle failed")
	}
	savePreview(t, tt, "startup-settings")
	login.err = errors.New("denied")
	click("登录后自动启动")
	if !a.openAtLogin || a.problem == "" {
		t.Fatal("login item failure not reported")
	}
	login.err = nil
	click("登录后自动启动")
	click("启动时隐藏主窗口")
	if p, err := loadStartup(dir); err != nil || p.Hidden || login.enabled || a.openAtLogin {
		t.Fatal("disabling startup failed")
	}
	if err := os.WriteFile(filepath.Join(dir, "startup.json"), []byte(`{"hidden":true,"invalid":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	if p, err := loadStartup(dir); err == nil || p.Hidden {
		t.Fatal("invalid preferences hid the entry point")
	}
}
