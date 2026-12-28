//go:build darwin && macbundle

// launchd starts this helper on demand. Only a verified GUI can open a session.
package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"easytier.desktop/internal/configstore"
	"easytier.desktop/internal/coreadapter"
	"easytier.desktop/internal/ipc"
	"easytier.desktop/internal/macservice"
	"easytier.desktop/internal/platform"
	"easytier.desktop/internal/service"
	"easytier.desktop/internal/supervisor"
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
	if os.Geteuid() != 0 || len(os.Args) != 1 {
		return errors.New("网络组件只能由 macOS 按需启动")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	defer cancel()
	return macservice.Serve(ctx, session)
}
func session(ctx context.Context, pid int, uid uint32, root string) error {
	const base = "/private/var/db"
	if err := platform.SecureDirectory(base); err != nil {
		return err
	}
	lock, err := supervisor.AcquireLock(filepath.Join(base, "EasyTierDesktop.lock"))
	if err != nil {
		return errors.New("另一网络进程正在运行，请稍后重试")
	}
	defer lock()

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
	profiles, err := configstore.OpenSession(uid)
	if err != nil {
		return fmt.Errorf("无法读取本机加密配置，原文件已保留。%w", err)
	}
	if ctx.Err() != nil {
		return nil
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
	return ipc.ServeSession(ctx, pid, ipc.Options{Endpoint: filepath.Join(root, "helper.sock"), AllowedUID: uid, Handler: s.Handle})
}
