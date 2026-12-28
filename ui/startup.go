package desktop

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/Cyenoch/mygoui/form"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// The OS owns the login item. Only window visibility is a user preference.
// Network startup choices stay with their encrypted profiles.
type startupPreferences struct {
	Hidden bool `json:"hidden"`
}

func loadStartup(dir string) (startupPreferences, error) {
	var prefs startupPreferences
	err := readPreferenceJSON(filepath.Join(dir, "startup.json"), &prefs)
	if errors.Is(err, os.ErrNotExist) {
		return startupPreferences{}, nil
	}
	if err != nil {
		return startupPreferences{}, err
	}
	return prefs, nil
}

type loginItems interface {
	OpenAtLogin() bool
	SetOpenAtLogin(bool) error
}

func (a *App) LoginMigrationFailed() {
	a.problem = "登录启动项无法更新，请在启动设置中确认。"
	a.win.Invalidate()
}

func (a *App) setLogin(enabled bool) {
	err := a.login.SetOpenAtLogin(enabled)
	a.openAtLogin = a.login.OpenAtLogin()
	if err != nil || a.openAtLogin != enabled {
		a.problem = "未能更新登录启动项，请检查系统的登录项设置。"
		return
	}
	a.problem = ""
}

func (a *App) setHidden(enabled bool) {
	prefs := startupPreferences{Hidden: enabled}
	if a.preferenceDir == "" || writePreferenceJSON(filepath.Join(a.preferenceDir, "startup.json"), prefs) != nil {
		a.problem = "无法保存启动设置，请检查用户配置目录。"
		return
	}
	a.startup = prefs
	a.problem = ""
}

func (a *App) startupSettings(c *ui.Context) {
	card(c, func() {
		section(c, "启动设置", "在「我的网络」中可为每个网络单独开启「启动时连接」。")
		login, hidden := a.openAtLogin, a.startup.Hidden
		loginHint := "使用当前账户登录系统时启动 EasyTier Desktop。系统仍可能要求管理员授权。"
		if isMac {
			loginHint = "登录时启动 EasyTier Desktop。请保持网络组件的后台运行权限开启。"
		}
		form.Switch(c.Key("open-at-login"), form.SwitchOptions{
			On: &login, Label: "登录后自动启动", OnChange: a.setLogin, Disabled: a.login == nil,
			Description: loginHint,
		})
		hint := "启动后仅显示系统托盘图标。单击图标或再次打开应用即可显示窗口。"
		if isMac {
			hint = "启动后仅显示菜单栏图标。从菜单栏选择「显示主窗口」即可打开窗口。"
		}
		form.Switch(c.Key("start-hidden"), form.SwitchOptions{
			On: &hidden, Label: "启动时隐藏主窗口", Description: hint,
			OnChange: a.setHidden, Disabled: a.preferenceDir == "" || (a.tray == nil && !hidden),
		})
	})
}

func (a *App) networkStartup(c *ui.Context, p Profile) {
	on := p.Autoconnect
	state := a.state(p.ID).ObservedState
	transitioning := isActive(state) && state != "Running"
	form.Switch(c.Key("auto-"+p.ID), form.SwitchOptions{
		On: &on, Label: "启动时连接", Size: form.SwitchSmall, Disabled: !a.connected || a.busy || transitioning,
		OnChange: func(enabled bool) {
			a.call("SetAutoconnect", map[string]any{"profile_id": p.ID, "enabled": enabled, "expected_revision": p.Revision}, func(raw json.RawMessage) {
				var result struct {
					Profile Profile `json:"profile"`
				}
				if json.Unmarshal(raw, &result) != nil || result.Profile.ID != p.ID || result.Profile.Autoconnect != enabled {
					a.problem = "未能确认自动连接设置，请重新检查。"
					return
				}
				for i, saved := range a.profiles {
					if saved.ID == p.ID && saved.Revision < result.Profile.Revision {
						a.profiles[i] = result.Profile
					}
				}
			})
		},
	}).Tooltip("下次启动 EasyTier Desktop 时自动连接「" + p.Name + "」，不影响当前连接。")
}

// Create hidden from the first frame. If the shell cannot provide a way
// back to the app, make its main window reachable instead.
func (a *App) startInTray() {
	if a.tray == nil {
		a.win.Show()
		return
	}
	if isMac {
		mygo.App.Dock.Hide()
		return
	}
	// Explorer may still be initializing at sign-in.
	time.AfterFunc(5*time.Second, func() {
		if a.ctx.Err() != nil {
			return
		}
		a.win.Update(func() {
			if a.tray == nil || a.win.IsVisible() {
				return
			}
			if b := a.tray.Bounds(); b.Width <= 0 || b.Height <= 0 {
				a.problem = "系统托盘暂不可用，已显示主窗口。"
				a.win.Show()
			}
		})
	})
}
