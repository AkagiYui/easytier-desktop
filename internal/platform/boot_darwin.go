//go:build darwin

package platform

import (
	"fmt"
	"golang.org/x/sys/unix"
	"strings"
)

// BootIdentity prefers the immutable boot-session UUID, with the kernel boot-time record as fallback.
func BootIdentity() string {
	if s, e := unix.Sysctl("kern.bootsessionuuid"); e == nil && strings.TrimSpace(s) != "" {
		return strings.TrimSpace(s)
	}
	t, e := unix.SysctlTimeval("kern.boottime")
	if e != nil {
		return ""
	}
	return fmt.Sprintf("%d:%d", t.Sec, t.Usec)
}
