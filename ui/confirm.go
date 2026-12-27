package desktop

import (
	"github.com/Cyenoch/mygoicons/lucide"
	kit "github.com/Cyenoch/mygoui"
	"github.com/Cyenoch/mygoui/overlay"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"runtime"
)

// macOS distinguishes closing a window from quitting the application.
// Intercept quit before MyGo starts closing windows so Cmd+Q still confirms.
func (a *App) installExitConfirmation() {
	off := mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if e.SessionEnding {
			a.exitApproved = true
		} else if isMac && !a.exitApproved {
			e.PreventDefault()
			a.requestExit()
		}
	})
	a.win.OnClosed(off)
	a.win.OnClose(func(e *mygo.CloseEvent) {
		if a.exitApproved {
			return
		}
		e.PreventDefault()
		if isMac {
			a.confirmExit = false
			a.revealSecret = false
			a.win.Hide()
			// Keep a Dock entry if the status item could not be created.
			if a.tray != nil {
				mygo.App.Dock.Hide()
			}
			return
		}
		a.requestExit()
	})
}

func (a *App) requestExit() {
	a.confirmDiscard = false
	a.confirmExport = false
	a.confirmExit = true
	a.revealSecret = false
	if !a.win.IsVisible() || a.win.IsMinimized() {
		a.showWindow()
	}
	a.win.Invalidate()
}

func (a *App) acceptExit() {
	if a.busy {
		return
	}
	a.exitApproved = true
	mygo.App.Quit()
}

func (a *App) confirmations(c *ui.Context) {
	if runtime.GOOS != "linux" {
		overlay.AlertDialog(c, &a.confirmExport, overlay.AlertDialogOptions{
			Title: "导出含密钥的 TOML？", Description: "将导出「" + a.exportProfile.Name + "」已保存的配置。文件包含明文网络密钥，也可能包含 ACL 组密钥和 WireGuard 私钥。请妥善保管，勿公开分享。",
			Icon: lucide.LockKeyhole(), Status: kit.ColorWarning, CancelLabel: "取消", ActionLabel: "选择保存位置",
			ActionDisabled: a.busy || !a.connected, OnAction: func() { a.exportTOML(a.exportProfile) },
		})
		message := "退出会停止后台网络进程，已保存的配置会保留。"
		if a.connected && len(a.visibleNetworks()) > 0 {
			switch {
			case isMac:
				message = "退出会断开所有网络。要保持连接，请取消并关闭窗口。"
			case a.tray != nil:
				message = "退出会断开所有网络。要保持连接，请取消并选择「" + trayLabel + "」。"
			default:
				message = "退出会断开所有网络。要保持连接，请取消并最小化窗口。"
			}
		}
		if a.dirty() {
			message += " 未保存的修改将丢失。"
		}
		if a.busy {
			message += " 请等待当前操作完成。"
		}
		overlay.AlertDialog(c, &a.confirmExit, overlay.AlertDialogOptions{
			Title: "退出 EasyTier Desktop？", Description: message, Icon: lucide.Power(), Status: kit.ColorDanger,
			CancelLabel: "取消", ActionLabel: "确认退出", Destructive: true, ActionDisabled: a.busy, OnAction: a.acceptExit,
		})
	}
	overlay.AlertDialog(c, &a.confirmDiscard, overlay.AlertDialogOptions{
		Title: "放弃未保存的修改？", Description: "返回网络列表后，这次编辑的内容将丢失。已保存的配置不会改变。",
		Icon: lucide.TriangleAlert(), Status: kit.ColorWarning, CancelLabel: "继续编辑", ActionLabel: "放弃修改",
		Destructive: true, OnAction: a.endEdit,
	})
}
