//go:build windows

package platform

import (
	"context"
	"errors"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"os"
	"unsafe"
)

type serviceHandler struct {
	run func(context.Context) error
	err error
}

func (h *serviceHandler) Execute(_ []string, r <-chan svc.ChangeRequest, s chan<- svc.Status) (bool, uint32) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s <- svc.Status{State: svc.StartPending}
	done := make(chan error, 1)
	go func() { done <- h.run(ctx) }()
	s <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case err := <-done:
			h.err = err
			if err != nil {
				return true, 1
			}
			return false, 0
		case c := <-r:
			switch c.Cmd {
			case svc.Interrogate:
				s <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				s <- svc.Status{State: svc.StopPending}
				cancel()
			}
		}
	}
}

// RunService refuses interactive execution and integrates with the SCM.
func RunService(run func(context.Context) error) error {
	ok, err := svc.IsWindowsService()
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("Helper requires Windows Service installation")
	}
	if err = BindChildJob(); err != nil {
		return err
	}
	h := &serviceHandler{run: run}
	if err = svc.Run("EasyTierDesktop", h); err != nil {
		return err
	}
	return h.err
}

// Lock reserves a single kernel object for the system service lifetime.
func Lock(_ string) (func(), error) {
	name, _ := windows.UTF16PtrFromString(`Global\EasyTierDesktopHelper-v1`)
	h, err := windows.CreateMutex(nil, false, name)
	if err != nil {
		if h != 0 {
			windows.CloseHandle(h)
		}
		return nil, err
	}
	return func() { windows.CloseHandle(h) }, nil
}

// SecureOperator reads the policy protected by installer-applied System/Admin ACLs.
func SecureOperator(path string) ([]byte, error) {
	if err := SecurePath(path); err != nil {
		return nil, err
	}
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("operator policy must be a regular file")
	}
	return os.ReadFile(path)
}

var serviceJob windows.Handle

// BindChildJob binds Helper before it can spawn Core. Children inherit this non-breakaway
// job automatically, covering the CreateProcess-to-per-instance-Job assignment window.
// The non-inheritable handle intentionally remains open for the entire Helper lifetime.
func BindChildJob() error {
	job, e := windows.CreateJobObject(nil, nil)
	if e != nil {
		return e
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, e = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); e != nil {
		windows.CloseHandle(job)
		return e
	}
	if e = windows.AssignProcessToJobObject(job, windows.CurrentProcess()); e != nil {
		windows.CloseHandle(job)
		return e
	}
	serviceJob = job
	return nil
}
