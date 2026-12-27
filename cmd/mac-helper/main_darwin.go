//go:build darwin && macbundle

// The authorized helper has no GUI and accepts only a PID and a random session ID.
package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"easytier.desktop/internal/configstore"
	"easytier.desktop/internal/coreadapter"
	"easytier.desktop/internal/ipc"
	"easytier.desktop/internal/platform"
	"easytier.desktop/internal/protocol"
	"easytier.desktop/internal/service"
	"easytier.desktop/internal/supervisor"
	"golang.org/x/sys/unix"
)

//go:embed bin/easytier-core bin/easytier-cli bin/manifest.json
var payload embed.FS

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func extract(root string) (string, error) {
	dir := filepath.Join(root, "bin")
	if err := os.Mkdir(dir, 0700); err != nil {
		return "", err
	}
	for _, name := range []string{"easytier-core", "easytier-cli", "manifest.json"} {
		data, err := payload.ReadFile("bin/" + name)
		if err != nil {
			return "", err
		}
		mode := os.FileMode(0700)
		if name == "manifest.json" {
			mode = 0600
		}
		if err = os.WriteFile(filepath.Join(dir, name), data, mode); err != nil {
			return "", err
		}
	}
	return dir, nil
}

func run() error {
	if len(os.Args) == 2 && os.Args[1] == "--self-test" && os.Geteuid() != 0 {
		dir, err := os.MkdirTemp("", "et-check-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		dir, err = filepath.EvalSymlinks(dir)
		if err != nil {
			return err
		}
		bin, err := extract(dir)
		if err != nil {
			return err
		}
		a, err := coreadapter.New(bin, false, true)
		if err != nil {
			return err
		}
		return service.ProbeLocalRPC(context.Background(), a, dir)
	}
	if os.Geteuid() != 0 || len(os.Args) != 3 || !configstore.ValidID(os.Args[2]) {
		return errors.New("无效的网络进程授权")
	}
	pid, err := strconv.Atoi(os.Args[1])
	if err != nil || pid < 2 || pid > 1<<31-1 {
		return errors.New("窗口进程无效")
	}
	parent, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(parent.Proc.P_pid) != pid || parent.Eproc.Ucred.Uid == 0 {
		return errors.New("无法验证窗口进程")
	}
	uid := parent.Eproc.Ucred.Uid
	const base = "/private/var/db"
	if err = platform.SecureDirectory(base); err != nil {
		return err
	}
	lock, err := supervisor.AcquireLock(filepath.Join(base, "EasyTierDesktopPortable.lock"))
	if err != nil {
		return errors.New("另一网络进程正在运行，请稍后重试")
	}
	defer lock()
	root := filepath.Join(base, "et-"+os.Args[2])
	if err = os.Mkdir(root, 0700); err != nil {
		return err
	}
	defer os.RemoveAll(root)
	if err = platform.SecurePrivatePath(root); err != nil {
		return err
	}
	bin, err := extract(root)
	if err != nil {
		return err
	}
	profiles, err := configstore.OpenPortable(uid)
	if err != nil {
		return fmt.Errorf("无法读取本机加密配置，原文件已保留。%w", err)
	}
	s, err := service.New(service.Options{Profiles: profiles, Trusted: true, BinaryDir: bin, StateDir: filepath.Join(root, "state")})
	if err != nil {
		return err
	}
	defer s.Close()
	if err = s.CheckReadiness(); err != nil {
		return err
	}
	// Traversal only. Private files live in 0700 subdirectories, and the
	// socket accepts only the verified desktop UID and process.
	if err = os.Chmod(root, 0711); err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	defer cancel()
	go func() {
		ticker := time.NewTicker(350 * time.Millisecond)
		defer ticker.Stop()
		for {
			current, e := unix.SysctlKinfoProc("kern.proc.pid", pid)
			if e != nil || current.Proc.P_starttime != parent.Proc.P_starttime || current.Eproc.Ucred.Uid != uid {
				cancel()
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return ipc.ServePortable(ctx, pid, ipc.Options{Endpoint: filepath.Join(root, "helper.sock"), AllowedUID: uid, Handler: func(ctx context.Context, r protocol.Request) protocol.Response {
		if r.Method == "SetAutoconnect" {
			return protocol.Response{ID: r.ID, Error: &protocol.Error{Code: "UNSUPPORTED", Message: "便携版不会自动连接"}}
		}
		return s.Handle(ctx, r)
	}})
}
