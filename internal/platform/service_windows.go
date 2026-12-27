//go:build windows

package platform

import (
	"errors"
	"golang.org/x/sys/windows"

	"os"
	"unsafe"
)

// Lock reserves a single kernel object for the desktop session.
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
