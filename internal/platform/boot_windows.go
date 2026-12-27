//go:build windows

package platform

import (
	"golang.org/x/sys/windows"
	"unsafe"
)

// BootIdentity reads the kernel boot environment GUID rather than estimating boot time.
func BootIdentity() string {
	var info struct {
		ID       windows.GUID
		Firmware uint32
		Padding  uint32
		Flags    uint64
	}
	var n uint32
	if e := windows.NtQuerySystemInformation(windows.SystemBootEnvironmentInformation, unsafe.Pointer(&info), uint32(unsafe.Sizeof(info)), &n); e != nil || n < 16 || info.ID == (windows.GUID{}) {
		return ""
	}
	return info.ID.String()
}
