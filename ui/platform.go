package desktop

import "runtime"

const isMac = runtime.GOOS == "darwin"

func desktopPlatform() string {
	if isMac {
		return "macOS · Apple Silicon"
	}
	if runtime.GOOS == "linux" {
		return "Linux"
	}
	return "Windows x64"
}

const trayLabel = "收起到托盘"

func profileStorage() (path, detail string) {
	if isMac {
		return "/private/var/db/EasyTierDesktop", "配置与密钥按本机用户加密保存。请用同一 macOS 账户打开。需要移除时，在「我的网络」中删除对应配置。"
	}
	if runtime.GOOS == "linux" {
		return "/var/lib/easytier-desktop", "网络配置由本机网络进程管理。"
	}
	return `C:\ProgramData\EasyTierDesktop`, "配置与密钥按 Windows 用户隔离。请在这台电脑上用同一 Windows 用户重新打开。要移除保存的信息，请在“我的网络”中删除对应配置。"
}

// HelperFailed reports a launch error without exposing raw child output.
func (a *App) HelperFailed(message string) {
	if a.ctx.Err() != nil {
		return
	}
	a.win.Update(func() {
		a.connected = false
		a.connectionStatus = "exited"
		a.connectionProblem = message
		a.launchFailure = message
		a.updateTray()
	})
}

// ShowNetworkApproval runs on the window thread, including on a hidden launch.
func (a *App) ShowNetworkApproval(open func()) {
	a.openNetworkApproval = open
	a.showWindow()
}
func (a *App) NetworkApproved() {
	a.win.Update(func() { a.openNetworkApproval = nil; go a.refresh() })
}
