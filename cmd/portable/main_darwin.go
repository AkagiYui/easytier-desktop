//go:build darwin && portable

package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"easytier.desktop/internal/configstore"
	"easytier.desktop/internal/ipc"
	desktop "easytier.desktop/ui"
	"github.com/egoist/mygo"
)

var helperSHA256 string

// The only path supplied to the shell is the shell-quoted source. Check the
// copy in a root-only workspace before executing it. Never run the UI as root.
func launchCommand(source, nonce string) string {
	return `set -eu
umask 077
cd /
d=$(/usr/bin/mktemp -d /private/var/db/et-launch.XXXXXXXX)
trap '/bin/rm -f "$d/helper"; /bin/rmdir "$d"' EXIT
/bin/cp '` + strings.ReplaceAll(source, "'", "'\\''") + `' "$d/helper"
/bin/chmod 700 "$d/helper"
digest=$(/usr/bin/shasum -a 256 < "$d/helper")
[ "${digest%% *}" = "` + helperSHA256 + `" ] || exit 65
/usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME=/var/root "$d/helper" ` + fmt.Sprint(os.Getpid()) + " " + nonce
}

const authorize = `on run argv
    with timeout of 604800 seconds
        do shell script (item 1 of argv) with administrator privileges with prompt "EasyTier Desktop 需要临时网络权限来创建虚拟网卡。退出后停止网络进程。"
    end timeout
end run`

func helperPath() (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	path := filepath.Join(filepath.Dir(self), "..", "Helpers", "EasyTierHelper")
	data, err := os.ReadFile(path)
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != helperSHA256 {
		return "", errors.New("内置网络组件不完整，请重新解压应用。")
	}
	return path, nil
}

func main() {
	mygo.App.SetName("EasyTier Desktop")
	path, err := helperPath()
	if len(os.Args) == 2 && os.Args[1] == "--self-test" {
		if err == nil {
			cmd := exec.Command(path, "--self-test")
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			err = cmd.Run()
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("PASS embedded helper and authenticated macOS Core/CLI (no TUN)")
		return
	}
	if os.Geteuid() == 0 || !mygo.App.RequestSingleInstanceLock() {
		return
	}
	mygo.App.WhenReady(func() {
		if err != nil {
			mygo.Dialog.Error("EasyTier Desktop", err.Error())
			mygo.App.Quit()
			return
		}
		nonce := configstore.NewID()
		exited := make(chan struct{})
		cmd := exec.Command("/usr/bin/osascript", "-e", authorize, launchCommand(path, nonce))
		client := ipc.NewPortable("/private/var/db/et-"+nonce+"/helper.sock", exited)
		a := desktop.OpenPortable(client)
		go func() {
			out, e := cmd.CombinedOutput()
			close(exited)
			if e != nil {
				msg := "无法启动网络组件。请检查管理员授权和应用完整性后重新打开。"
				if strings.Contains(string(out), "-128") {
					msg = "已取消管理员授权。请重新打开应用并允许创建虚拟网卡。"
				}
				a.HelperFailed(msg)
			}
		}()
	})
	if err = mygo.App.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
