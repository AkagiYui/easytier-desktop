//go:build windows

package supervisor

import (
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// Guard each handle through TerminateJobObject so Wait cannot close and
// recycle it between lookup and termination during portable shutdown.
var jobsMu sync.Mutex
var jobs = make(map[*exec.Cmd]windows.Handle)

// Configure prevents console allocation even for short-lived CLI queries.
// Redirecting stdout alone still lets Windows create a visible console.
func Configure(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW, HideWindow: true}
}

// Attach puts the newly started Core in a kill-on-close Job owned by Helper.
// The start-to-assignment window needs native fault-injection acceptance before release.
func Attach(cmd *exec.Cmd) (func(), error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	fail := func(e error) (func(), error) { windows.CloseHandle(job); return nil, e }
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		return fail(err)
	}
	p, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		return fail(err)
	}
	defer windows.CloseHandle(p)
	if err = windows.AssignProcessToJobObject(job, p); err != nil {
		return fail(err)
	}
	jobsMu.Lock()
	jobs[cmd] = job
	jobsMu.Unlock()
	return func() {
		jobsMu.Lock()
		defer jobsMu.Unlock()
		if j, ok := jobs[cmd]; ok {
			delete(jobs, cmd)
			windows.CloseHandle(j)
		}
	}, nil
}

// Stop terminates the Job through its retained kernel handle, including descendants.
func Stop(cmd *exec.Cmd, _ time.Duration) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	jobsMu.Lock()
	defer jobsMu.Unlock()
	if j, ok := jobs[cmd]; ok {
		return windows.TerminateJobObject(j, 0)
	}
	err := cmd.Process.Kill()
	if errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	return err
}
