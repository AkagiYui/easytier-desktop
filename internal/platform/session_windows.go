//go:build windows

package platform

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
)

// PinSessionBase holds the fixed parent of the random workspace open without
// FILE_SHARE_DELETE until after the entire workspace has been removed.
// Only the session helper can establish this boundary. No path comes from IPC.
func PinSessionBase() (string, func(), error) {
	p, err := windows.UTF16PtrFromString(sessionBase)
	if err != nil {
		return "", nil, err
	}
	h, err := windows.CreateFile(p, windows.FILE_LIST_DIRECTORY|windows.FILE_READ_ATTRIBUTES|windows.READ_CONTROL,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return "", nil, fmt.Errorf("无法锁定 %s：%w", sessionBase, err)
	}
	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(h, &info); err == nil {
		if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			err = errors.New("ProgramData 必须是本机目录，不能是重解析点")
		}
	}
	if err == nil {
		err = checkPathEntry(sessionBase, false)
	}
	if err != nil {
		windows.CloseHandle(h)
		return "", nil, err
	}
	if !sessionBasePinned.CompareAndSwap(false, true) {
		windows.CloseHandle(h)
		return "", nil, errors.New("网络进程工作目录已锁定")
	}
	return sessionBase, func() {
		sessionBasePinned.Store(false)
		windows.CloseHandle(h)
	}, nil
}
