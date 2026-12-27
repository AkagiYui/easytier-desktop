package desktop

import "runtime"

const macPortable = runtime.GOOS == "darwin"

func portablePlatform() string {
	if macPortable {
		return "macOS · Apple Silicon"
	}
	return "Windows x64"
}

func trayAction() string {
	if macPortable {
		return "收起到菜单栏"
	}
	return "收起到托盘"
}

func portableStorage() (path, detail string) {
	if macPortable {
		return "/private/var/db/EasyTierDesktopPortable", "配置与密钥按本机用户加密保存。请用同一 macOS 账户打开。需要移除时，在「我的网络」中删除对应配置。"
	}
	return `C:\ProgramData\EasyTierDesktopPortable`, "配置与密钥按 Windows 用户隔离。请在这台电脑上用同一 Windows 用户重新打开。要移除保存的信息，请在“我的网络”中删除对应配置。"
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
