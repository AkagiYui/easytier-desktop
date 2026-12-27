//go:build windows && portable

// One image, two processes. Only the short-lived network helper requests UAC.
package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"easytier.desktop/internal/configstore"
	"easytier.desktop/internal/ipc"
	"easytier.desktop/internal/platform"
	"easytier.desktop/internal/protocol"
	"easytier.desktop/internal/service"
	desktop "easytier.desktop/ui"
	"github.com/egoist/mygo"
	"golang.org/x/sys/windows"
)

//go:embed payload.zip
var payload []byte
var payloadHash string

func wide(s string) *uint16 { p, _ := windows.UTF16PtrFromString(s); return p }

func main() {
	if err := run(); err != nil && !errors.Is(err, windows.ERROR_CANCELLED) {
		if len(os.Args) > 1 && os.Args[1] == "--self-test" {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		windows.MessageBox(0, wide(err.Error()), wide("EasyTier Desktop · 便携版"), windows.MB_ICONERROR)
		os.Exit(1)
	}
}

func run() error {
	elevated := windows.GetCurrentProcessToken().IsElevated()
	var nonce [16]byte
	if elevated && len(os.Args) == 2 && os.Args[1] == "--self-test" {
		return selfTest()
	}
	diagnostic := len(os.Args) == 4 && os.Args[1] == "--self-test"
	if len(os.Args) == 4 && (os.Args[1] == "--portable-helper" || diagnostic) && elevated {
		pid, e := strconv.ParseUint(os.Args[2], 10, 32)
		if e != nil || pid == 0 || len(os.Args[3]) != 32 {
			return errors.New("无效的便携会话")
		}
		if _, e = hex.Decode(nonce[:], []byte(os.Args[3])); e != nil {
			return e
		}
		return helper(uint32(pid), nonce, diagnostic)
	}
	if len(os.Args) != 1 || elevated {
		return errors.New("请用普通用户直接双击便携版，程序会单独请求网络权限。")
	}
	// A second double-click should restore the hidden desktop without another UAC prompt.
	mygo.App.SetName("EasyTier Desktop Portable")
	if !mygo.App.RequestSingleInstanceLock() {
		return nil
	}
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	process, err := startHelper(exe, fmt.Sprintf("--portable-helper %d %x", os.Getpid(), nonce))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(process)
	pid, err := windows.GetProcessId(process)
	if err != nil {
		return err
	}
	client := ipc.NewPortable(nonce, pid, process)
	mygo.App.WhenReady(func() { desktop.OpenPortable(client) })
	return mygo.App.Run()
}

// SHELLEXECUTEINFOW for the x64 Windows target. Retain the elevated process
// handle so the GUI can verify the kernel-reported server identity.
type shellExecuteInfo struct {
	Size, Mask                        uint32
	Window                            windows.HWND
	Verb, File, Parameters, Directory *uint16
	Show                              int32
	Instance                          windows.Handle
	IDList                            uintptr
	Class                             *uint16
	Key                               windows.Handle
	Hotkey                            uint32
	Icon, Process                     windows.Handle
}

func startHelper(exe, args string) (windows.Handle, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err == nil {
		defer windows.CoUninitialize()
	}
	const keepProcess, waitForLaunch = 0x40, 0x100
	info := shellExecuteInfo{Mask: keepProcess | waitForLaunch, Verb: wide("runas"), File: wide(exe), Parameters: wide(args), Show: windows.SW_SHOWNORMAL}
	info.Size = uint32(unsafe.Sizeof(info))
	proc := windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")
	ok, _, err := proc.Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return 0, fmt.Errorf("启动临时网络进程失败：%w", err)
	}
	if info.Process == 0 {
		return 0, errors.New("未取得临时网络进程句柄")
	}
	return info.Process, nil
}

func identifyGUI(parent windows.Handle) (string, error) {
	buf := make([]uint16, 32768)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(parent, 0, &buf[0], &n); err != nil {
		return "", err
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(filepath.Clean(windows.UTF16ToString(buf[:n])), filepath.Clean(exe)) {
		return "", errors.New("便携版界面与网络进程不匹配")
	}
	var token windows.Token
	if err = windows.OpenProcessToken(parent, windows.TOKEN_QUERY, &token); err != nil {
		return "", err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return "", err
	}
	return user.User.Sid.String(), nil
}

// Make new files administrator-owned even on machines where elevated tokens
// default to the user's SID. This only changes this helper process's defaults.
func setOwner() error {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_DEFAULT, &token); err != nil {
		return err
	}
	defer token.Close()
	sid, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return err
	}
	owner := struct{ Owner *windows.SID }{sid}
	return windows.SetTokenInformation(token, windows.TokenOwner, (*byte)(unsafe.Pointer(&owner)), uint32(unsafe.Sizeof(owner)))
}

func helper(pid uint32, nonce [16]byte, diagnostic bool) (result error) {
	parent, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(parent)
	sid, err := identifyGUI(parent)
	if err != nil {
		return fmt.Errorf("无法验证便携版窗口：%w", err)
	}
	if err = platform.BindChildJob(); err != nil {
		return fmt.Errorf("无法启动进程监督：%w", err)
	}
	unlock, err := platform.Lock("")
	if err != nil {
		return fmt.Errorf("便携版可能已在运行：%w", err)
	}
	defer unlock()
	if err = setOwner(); err != nil {
		return fmt.Errorf("无法保护临时文件：%w", err)
	}
	if fmt.Sprintf("%x", sha256.Sum256(payload)) != payloadHash {
		return errors.New("内嵌组件校验失败")
	}
	z, err := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		return err
	}
	base, releaseBase, err := platform.PinPortableBase()
	if err != nil {
		return fmt.Errorf("检查临时目录失败：%w", err)
	}
	defer releaseBase()
	var id [16]byte
	if _, err = rand.Read(id[:]); err != nil {
		return err
	}
	root := filepath.Join(base, fmt.Sprintf("EasyTierPortable-%x", id))
	if err = platform.CreateProtectedDirectory(root, false); err != nil {
		return fmt.Errorf("创建便携版工作目录失败：%w", err)
	}
	defer func() {
		for i := 0; i < 12; i++ {
			err = os.RemoveAll(root)
			if err == nil {
				return
			}
			time.Sleep(250 * time.Millisecond)
		}
		result = errors.Join(result, fmt.Errorf("无法完全清理临时目录 %s：%w", root, err))
	}()
	if err = os.CopyFS(root, z); err != nil {
		return fmt.Errorf("解压网络组件失败：%w", err)
	}
	// Only the encrypted profile database persists. Keep diagnostics completely
	// separate so self-tests cannot read or overwrite user profiles.
	profileBase := base
	if diagnostic {
		profileBase = root
	}
	profiles, err := configstore.OpenPortable(profileBase, sid)
	if err != nil {
		return fmt.Errorf("无法打开加密的网络配置，请检查本机配置文件和目录权限。原文件已保留。%w", err)
	}
	s, err := service.New(service.Options{Profiles: profiles, StateDir: filepath.Join(root, "state"), BinaryDir: filepath.Join(root, "bin"), Trusted: true})
	if err != nil {
		return fmt.Errorf("临时网络进程初始化失败：%w", err)
	}
	defer func() { result = errors.Join(result, s.Close()) }()
	if err = s.CheckReadiness(); err != nil {
		return fmt.Errorf("便携版自检失败：%w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if diagnostic {
		for _, prefix := range []string{"10.174.8.", "10.174.9."} {
			peer, err := startTestPeer(ctx, root, prefix)
			if err != nil {
				return fmt.Errorf("test peer: %w", err)
			}
			defer func() { _ = peer.Stop(); <-peer.Done }()
		}
	}
	// Polling also lets us join the watcher before closing its process handle.
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			status, err := windows.WaitForSingleObject(parent, 200)
			if err != nil || status != uint32(windows.WAIT_TIMEOUT) {
				cancel()
				return
			}
		}
	}()
	err = ipc.ServePortable(ctx, nonce, pid, ipc.Options{AllowedSID: sid, Handler: func(ctx context.Context, r protocol.Request) protocol.Response {
		if r.Method == "SetAutoconnect" {
			return protocol.Response{ID: r.ID, Error: &protocol.Error{Code: "UNSUPPORTED", Message: "便携版不注册开机任务"}}
		}
		return s.Handle(ctx, r)
	}})
	cancel()
	<-done
	return err
}
