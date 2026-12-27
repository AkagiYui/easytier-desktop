//go:build darwin

package ipc

import (
	"golang.org/x/sys/unix"
	"net"
)

// DefaultEndpoint is fixed by the LaunchDaemon installation contract.
func DefaultEndpoint() string { return "/var/run/easytier-desktop/helper.sock" }
func peerUID(c net.Conn) (uint32, error) {
	raw, err := c.(*net.UnixConn).SyscallConn()
	if err != nil {
		return 0, err
	}
	var uid uint32
	var inner error
	err = raw.Control(func(fd uintptr) {
		var cr *unix.Xucred
		cr, inner = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
		if inner == nil {
			uid = cr.Uid
		}
	})
	if err != nil {
		return 0, err
	}
	return uid, inner
}
