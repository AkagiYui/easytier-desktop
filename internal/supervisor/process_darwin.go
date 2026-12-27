//go:build darwin

package supervisor

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// Configure deliberately keeps Core in the Helper's launchd-owned process group.
// Creating a new group here would defeat launchd AbandonProcessGroup=false cleanup.
func Configure(cmd *exec.Cmd)              { cmd.SysProcAttr = &syscall.SysProcAttr{} }
func Attach(cmd *exec.Cmd) (func(), error) { return func() {}, nil }

// Stop uses the retained direct-child process handle; launchd reaps the service group on Helper exit.
func Stop(cmd *exec.Cmd, timeout time.Duration) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	if e := cmd.Process.Signal(syscall.SIGTERM); e != nil {
		if errors.Is(e, os.ErrProcessDone) {
			return nil
		}
		return e
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if e := cmd.Process.Signal(syscall.Signal(0)); errors.Is(e, os.ErrProcessDone) {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	e := cmd.Process.Kill()
	if errors.Is(e, os.ErrProcessDone) {
		return nil
	}
	return e
}
