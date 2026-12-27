//go:build darwin

package main

import (
	"context"
	"easytier.desktop/internal/platform"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"
	"time"
)

const unitPath = "/Library/LaunchDaemons/com.easytier.desktop.helper.plist"
const launchLabel = "system/com.easytier.desktop.helper"

func requireAdmin() error {
	if os.Geteuid() != 0 {
		return errors.New("administrator-approved signed package invocation required")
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
	if public || path == "/Library/Application Support/EasyTierDesktop" {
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
func nativeVerify(root string) error {
	for _, n := range []string{"easytier-installer", "easytier-helper", "easytier-healthcheck", "easytier-desktop", "easytier-core", "easytier-cli"} {
		if e := nativeVerifyExecutable(filepath.Join(root, "bin", n)); e != nil {
			return e
		}
	}
	return fixedCommand("/usr/sbin/spctl", "--assess", "--type", "execute", filepath.Join(root, "bin/easytier-installer"))
}
func nativeVerifyExecutable(path string) error {
	if !regexp.MustCompile(`^[A-Z0-9]{10}$`).MatchString(AppleTeamID) {
		return errors.New("compiled Developer ID team identity is not configured")
	}
	requirement := `anchor apple generic and certificate leaf[subject.OU] = "` + AppleTeamID + `" and certificate 1[field.1.2.840.113635.100.6.2.6] exists and certificate leaf[field.1.2.840.113635.100.6.1.13] exists`
	return fixedCommand("/usr/bin/codesign", "--verify", "--strict", "-R", requirement, path)
}
func fixedCommand(exe string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, exe, args...)
	c.Env = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LANG=C"}
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	return c.Run()
}
func serviceLoaded() (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, "/bin/launchctl", "print", launchLabel)
	c.Env = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LANG=C"}
	e := c.Run()
	if e == nil {
		return true, nil
	}
	var x *exec.ExitError
	if errors.As(e, &x) && (x.ExitCode() == 113 || x.ExitCode() == 3) {
		return false, nil
	}
	return false, e
}
func nativeStop() error {
	loaded, e := serviceLoaded()
	if e != nil {
		return e
	}
	if !loaded {
		return nil
	}
	return fixedCommand("/bin/launchctl", "bootout", launchLabel)
}
func nativeRegister() error {
	b, e := os.ReadFile(filepath.Join(locations().Install, "packaging/macos/com.easytier.desktop.helper.plist"))
	if e != nil {
		return e
	}
	return writeProtected(unitPath, b, 0644, true)
}
func nativeStart() error {
	loaded, e := serviceLoaded()
	if e != nil {
		return e
	}
	if !loaded {
		if e = fixedCommand("/bin/launchctl", "bootstrap", "system", unitPath); e != nil {
			return e
		}
	}
	return fixedCommand("/bin/launchctl", "kickstart", launchLabel)
}
func nativeUnregister() error {
	if e := nativeStop(); e != nil {
		return e
	}
	if e := os.Remove(unitPath); e != nil && !os.IsNotExist(e) {
		return e
	}
	return nil
}
func registerRecovery() error   { return nil } // the single LaunchDaemon directly execs the protected recovery launcher
func unregisterRecovery() error { return nil }
func removeRecovery() error     { return os.RemoveAll(locations().Work) }
func launchHelper() error {
	exe := filepath.Join(platform.SystemPaths().Binaries, "easytier-helper")
	if e := platform.SecurePath(exe); e != nil {
		return e
	}
	return syscall.Exec(exe, []string{exe}, []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LANG=C"})
}
