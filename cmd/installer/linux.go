//go:build linux

package main

import (
	"context"
	"easytier.desktop/internal/platform"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

const unitPath = "/etc/systemd/system/easytier-desktop.service"

func requireAdmin() error {
	if os.Geteuid() != 0 {
		return errors.New("administrator-approved package invocation required")
	}
	return nil
}
func parseOperator(s string) (platform.Operator, error) {
	uid, e := strconv.ParseUint(s, 10, 32)
	if e != nil || uid == 0 {
		return platform.Operator{}, errors.New("one non-root numeric UID required")
	}
	return platform.Operator{UID: uint32(uid)}, nil
}
func prepareDirectory(path string, public bool) error {
	mode := os.FileMode(0700)
	if public {
		mode = 0755
	}
	return ensureUnixDirectory(path, mode)
}
func protectFile(path string, public bool) error {
	if e := os.Chown(path, 0, 0); e != nil {
		return e
	}
	st, e := os.Lstat(path)
	if e != nil {
		return e
	}
	mode := st.Mode().Perm() & 0700
	if public {
		mode |= 0444
		if st.Mode().Perm()&0100 != 0 {
			mode |= 0111
		}
	}
	return os.Chmod(path, mode)
}
func protectTree(path string, public bool) error {
	return filepath.WalkDir(path, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.Type()&os.ModeSymlink != 0 {
			return errors.New("installation symlink rejected")
		}
		if d.IsDir() {
			return prepareDirectory(p, public)
		}
		return protectFile(p, public)
	})
}
func replaceFile(a, b string) error {
	if e := os.Rename(a, b); e != nil {
		return e
	}
	d, e := os.Open(filepath.Dir(b))
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
}
func nativeVerify(_ string) error           { return nil }
func nativeVerifyExecutable(_ string) error { return nil } // exact bytes already authenticated in protected staged bundle
func ctl(args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, "/usr/bin/systemctl", args...)
	c.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C"}
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	return c.Run()
}
func nativeStop() error {
	if _, e := os.Stat(unitPath); os.IsNotExist(e) {
		return nil
	}
	return ctl("stop", "easytier-desktop.service")
}
func nativeRegister() error {
	b, e := os.ReadFile(filepath.Join(locations().Install, "packaging/linux/easytier-desktop.service"))
	if e != nil {
		return e
	}
	if e = writeProtected(unitPath, b, 0644, true); e != nil {
		return e
	}
	if e = ctl("daemon-reload"); e != nil {
		return e
	}
	return ctl("enable", "easytier-desktop.service")
}
func nativeStart() error { return ctl("start", "easytier-desktop.service") }
func nativeUnregister() error {
	if _, e := os.Stat(unitPath); os.IsNotExist(e) {
		return nil
	}
	if e := ctl("disable", "easytier-desktop.service"); e != nil {
		return e
	}
	if e := os.Remove(unitPath); e != nil {
		return e
	}
	return ctl("daemon-reload")
}
func registerRecovery() error   { return nil } // the single service uses the stable launcher, not a second service
func unregisterRecovery() error { return nil }
func removeRecovery() error     { return os.RemoveAll(locations().Work) }
func launchHelper() error {
	exe := filepath.Join(platform.SystemPaths().Binaries, "easytier-helper")
	if e := platform.SecurePath(exe); e != nil {
		return e
	}
	return syscall.Exec(exe, []string{exe}, []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C"})
}
