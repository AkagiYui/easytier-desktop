package desktop

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Reuse the sidebar mark, with a solid background for both taskbar themes.
func portableIcon() ([]byte, error) { return AppIcon(48) }

// AppIcon rasterizes the native sidebar symbol for app bundles and status items.
func AppIcon(size int) ([]byte, error) {
	tile := ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 48 48"><rect width="48" height="48" rx="12" fill="#454ec9"/></svg>`)).Image(size, size, nil)
	inset := size / 8
	mark := lucide.Waypoints().Image(size-2*inset, size-2*inset, color.White)
	draw.Draw(tile, tile.Bounds().Inset(inset), mark, image.Point{}, draw.Over)
	var buf bytes.Buffer
	err := png.Encode(&buf, tile)
	return buf.Bytes(), err
}

func (a *App) trayStatus() string {
	if !a.connected {
		if a.connectionStatus == "exited" {
			return "网络进程已退出"
		}
		return "等待同步"
	}
	count, peers := a.runningTotals()
	if count > 0 {
		return fmt.Sprintf("运行中 %d 个网络 · 在线对端 %d", count, peers)
	}
	if ps := a.visibleNetworks(); len(ps) > 0 {
		return stateLabel(a.state(ps[0].ID).ObservedState)
	}
	return "已停止"
}

func (a *App) updateTray() {
	if a.tray == nil {
		return
	}
	tip := "EasyTier Desktop · " + a.trayStatus()
	var key string
	for _, p := range a.visibleNetworks() {
		key += p.ID + p.Name + a.state(p.ID).ObservedState
	}
	if tip != a.trayTip || key != a.trayNetworks {
		a.trayNetworks = key
		a.tray.SetToolTip(tip)
		a.trayTip = tip
		if macPortable {
			a.tray.SetMenu(a.trayMenu())
		}
	}
}

func (a *App) showWindow() {
	if macPortable && mygo.App.ActivationPolicy() == mygo.ActivationPolicyAccessory {
		mygo.App.Dock.Show()
	}
	if a.win.IsMinimized() {
		a.win.Restore()
	}
	a.win.Show()
	a.win.Focus()
	go a.refresh()
}

// Windows invokes OnRightClick before displaying the native menu. Resolve the
// available actions at that point, and recheck the live state on selection.
func (a *App) trayMenu() *mygo.Menu {
	items := []*mygo.MenuItem{
		{Label: a.trayStatus(), Disabled: true},
		mygo.Separator(),
		{Label: "显示主窗口", Click: func(*mygo.MenuItem, *mygo.Window) { a.showWindow() }},
		{Label: "在线节点", Click: func(*mygo.MenuItem, *mygo.Window) {
			a.page = "nodes"
			a.deleting = deleteTarget{}
			a.win.Invalidate()
			a.showWindow()
		}},
	}
	for _, p := range a.visibleNetworks() {
		if !a.connected || !isActive(a.state(p.ID).ObservedState) {
			continue
		}
		items = append(items, &mygo.MenuItem{Label: "断开 · " + p.Name, Disabled: a.busy && !macPortable, Click: func(*mygo.MenuItem, *mygo.Window) {
			if a.connected && isActive(a.state(p.ID).ObservedState) && !a.busy {
				a.lifecycle("StopNetwork", p)
			}
		}})
	}
	return mygo.NewMenu(append(items, mygo.Separator(), &mygo.MenuItem{Label: "退出并断网", Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }}))
}

func (a *App) installTray() {
	off := mygo.App.OnSecondInstance(func([]string, string) { a.showWindow() })
	a.win.OnClosed(off)
	if macPortable {
		a.win.OnClosed(mygo.App.OnActivate(func(visible bool) {
			if !visible {
				a.showWindow()
			}
		}))
	}
	data, err := portableIcon()
	if err == nil {
		_ = a.win.SetIcon(data)
		a.trayTip = "EasyTier Desktop · " + a.trayStatus()
		a.tray, err = mygo.NewTray(mygo.TrayOptions{ID: "easytier.desktop.portable", Icon: data, ToolTip: a.trayTip})
	}
	if err != nil {
		a.problem = "无法创建状态图标。请使用窗口最小化按钮保持后台连接。"
		if macPortable {
			a.problem = "无法创建菜单栏图标。关闭窗口后，可从 Dock 重新打开。"
		}
		return
	}
	t := a.tray
	if macPortable {
		t.SetMenu(a.trayMenu())
	} else {
		t.OnClick(a.showWindow)
		t.OnRightClick(func() { t.SetMenu(a.trayMenu()) })
	}
	a.win.OnClosed(func() {
		t.Destroy()
		a.tray = nil
	})
}

func (a *App) hideToTray() {
	if a.tray == nil {
		return
	}
	// NewTray queues Shell_NotifyIcon. Never hide the only window if Explorer
	// has not actually registered an icon through which it can be restored.
	b := a.tray.Bounds()
	if b.Width <= 0 || b.Height <= 0 {
		a.problem = "系统状态图标暂不可用。请稍后重试，或使用窗口最小化按钮。"
		return
	}
	a.win.Hide()
}
