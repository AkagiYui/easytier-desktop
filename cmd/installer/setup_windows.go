//go:build windows && personalsetup

// This entry point is compiled separately with a signed bundle embedded in it.
// The recovery program and ordinary CLI installer never include this code.
package main

import (
	"archive/zip"
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"easytier.desktop/internal/platform"
	"golang.org/x/sys/windows"
)

//go:embed payload.zip
var payload []byte

func wide(s string) *uint16 { p, _ := windows.UTF16PtrFromString(s); return p }
func dialog(body string, style uint32) int32 {
	result, _ := windows.MessageBox(0, wide(body), wide("EasyTier Desktop · Windows x64 个人版"), style)
	return result
}
func main() {
	if e := setup(); e != nil {
		dialog("操作失败。请先关闭 EasyTier Desktop 窗口，检查错误后重试。\n\n"+e.Error(), windows.MB_ICONERROR)
		os.Exit(1)
	}
}
func setup() error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	sid := user.User.Sid.String()
	if !windows.GetCurrentProcessToken().IsElevated() {
		if len(os.Args) != 1 {
			return errors.New("请双击安装程序")
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		return windows.ShellExecute(0, wide("runas"), wide(exe), wide(sid), nil, windows.SW_SHOWNORMAL)
	}
	if len(os.Args) == 2 {
		sid = os.Args[1]
	} else if len(os.Args) != 1 {
		return errors.New("参数无效")
	}
	op, err := parseOperator(sid)
	if err != nil {
		return err
	}
	account, _ := windows.StringToSid(op.SID)
	name, domain, _, err := account.LookupAccount("")
	if err != nil {
		return err
	}
	loc := locations()
	if err = prepareDirectory(loc.Work, false); err != nil {
		return err
	}
	args := []string{"install", op.SID}
	policy := platform.SystemPaths().Operator
	if _, err = os.Lstat(policy); err == nil {
		data, e := platform.SecureOperator(policy)
		if e != nil {
			return e
		}
		var current platform.Operator
		if json.Unmarshal(data, &current) != nil || current.SID != op.SID {
			return errors.New("请用原安装账号运行，授权账号未更改")
		}
		if _, e = os.Stat(loc.Install); e == nil {
			switch dialog("已检测到安装。请先退出桌面窗口。\n\n是：修复或更新，同时保留配置。\n否：卸载，保留配置及密钥。\n取消：退出。", windows.MB_YESNOCANCEL|windows.MB_ICONQUESTION) {
			case 6:
			case 7:
				if dialog("确定停止网络并卸载？配置和密钥会保留在系统保护目录中。", windows.MB_OKCANCEL|windows.MB_ICONWARNING) != 1 {
					return nil
				}
				err = run([]string{"uninstall"})
				if err != nil && !errors.Is(err, errRebootRequired) {
					return err
				}
				_ = os.Remove(startLink)
				msg := "已卸载，保留配置和密钥。"
				if err != nil {
					msg += "请重启 Windows 以完成文件清理。"
				}
				dialog(msg, windows.MB_ICONINFORMATION)
				return nil
			default:
				return nil
			}
		} else if !os.IsNotExist(e) {
			return e
		}
		args = []string{"repair"}
	} else if !os.IsNotExist(err) {
		return err
	} else {
		// Do not take over a service belonging to a different installation.
		m, s, e := openService()
		if e == nil {
			s.Close()
			m.Disconnect()
			return errors.New("已有同名系统服务，未覆盖原有安装")
		}
		if !errors.Is(e, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return e
		}
	}
	if dialog(fmt.Sprintf("将安装系统服务和开机恢复任务。授权账号为 %s\\%s。\n\n程序目录：%s\n连接时将创建虚拟网卡并添加 EasyTier 防火墙规则，请只加入可信网络。关闭窗口后网络仍会运行。\n\n此个人构建没有 Windows 发布者证书。确定继续？", domain, name, loc.Install), windows.MB_OKCANCEL|windows.MB_ICONINFORMATION) != 1 {
		return nil
	}
	// Keep extraction outside the transaction directory, including during rollback.
	root, err := os.MkdirTemp(loc.Work, "payload-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)
	z, err := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		return err
	}
	if err = os.CopyFS(root, z); err != nil {
		return err
	}
	if err = runFrom(args, root); err != nil {
		return err
	}
	message := "服务已通过检查。请从开始菜单打开 EasyTier Desktop，进入“我的网络”创建配置。"
	if err = createShortcut(); err != nil {
		message = "服务已通过检查，但创建快捷方式失败。请用普通用户打开：\n" + filepath.Join(platform.SystemPaths().Binaries, "easytier-desktop.exe")
	}
	dialog(message, windows.MB_ICONINFORMATION)
	return nil
}

const startLink = `C:\ProgramData\Microsoft\Windows\Start Menu\Programs\EasyTier Desktop.lnk`

func createShortcut() error {
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	// Only fixed admin-owned destinations, never user-provided command fragments.
	ps := filepath.Join(sys, "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.Command(ps, "-NoProfile", "-NonInteractive", "-Command",
		`$ErrorActionPreference='Stop'; $l=(New-Object -ComObject WScript.Shell).CreateShortcut('`+startLink+`'); $l.TargetPath='C:\Program Files\EasyTierDesktop\bin\easytier-desktop.exe'; $l.Save()`)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Stdout = io.Discard
	return cmd.Run()
}
