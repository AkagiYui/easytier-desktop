//go:build linux

package platform

import (
	"os"
	"strings"
)

// BootIdentity is the kernel-generated identifier, unaffected by wall-clock adjustment.
func BootIdentity() string {
	b, e := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if e != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
