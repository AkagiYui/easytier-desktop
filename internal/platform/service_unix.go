//go:build linux || darwin

package platform

import (
	"context"
	"errors"
	"golang.org/x/sys/unix"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
)

// RunService binds service termination signals to graceful child shutdown.
func RunService(run func(context.Context) error) error {
	if os.Geteuid() != 0 {
		return errors.New("Helper must be installed as a system service")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return run(ctx)
}

// Lock holds a kernel advisory lock in a protected service directory.
func Lock(state string) (func(), error) {
	f, err := os.OpenFile(filepath.Join(state, "helper.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return func() { unix.Flock(int(f.Fd()), unix.LOCK_UN); f.Close() }, nil
}

// SecureOperator verifies ownership and permissions before reading installation policy.
func SecureOperator(path string) ([]byte, error) {
	if err := SecureDirectory(filepath.Dir(path)); err != nil {
		return nil, err
	}
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0022 != 0 {
		return nil, errors.New("unsafe operator policy permissions")
	}
	if st.Sys().(*syscall.Stat_t).Uid != 0 {
		return nil, errors.New("operator policy must be root owned")
	}
	return os.ReadFile(path)
}

// SecureDirectory rejects writable or symlinked service directories and ancestors.
func SecureDirectory(path string) error {
	path = filepath.Clean(path)
	for {
		st, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !st.IsDir() || st.Mode().Perm()&0022 != 0 || st.Sys().(*syscall.Stat_t).Uid != 0 {
			return errors.New("service path is not root-owned and protected")
		}
		parent := filepath.Dir(path)
		if parent == path {
			return nil
		}
		path = parent
	}
}

// SecurePath verifies a protected regular file or directory and all its ancestors.
func SecurePath(path string) error {
	st, e := os.Lstat(path)
	if e != nil {
		return e
	}
	if st.IsDir() {
		return SecureDirectory(path)
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0022 != 0 || st.Sys().(*syscall.Stat_t).Uid != 0 {
		return errors.New("unsafe privileged file")
	}
	return SecureDirectory(filepath.Dir(path))
}

// SecurePrivatePath requires root ownership and no group/other access for service secrets.
func SecurePrivatePath(path string) error {
	st, e := os.Lstat(path)
	if e != nil {
		return e
	}
	if st.Mode().Perm()&0077 != 0 {
		return errors.New("private service path has group or other access")
	}
	return SecurePath(path)
}
