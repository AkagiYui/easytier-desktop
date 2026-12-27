//go:build linux

package ipc

import (
	"context"
	"golang.org/x/sys/unix"
	"net"
)

// DefaultEndpoint is fixed by the system installation contract.
func DefaultEndpoint() string { return "/run/easytier-desktop/helper.sock" }
func peerUID(c net.Conn) (uint32, error) {
	raw, err := c.(*net.UnixConn).SyscallConn()
	if err != nil {
		return 0, err
	}
	var uid uint32
	var inner error
	err = raw.Control(func(fd uintptr) {
		var cr *unix.Ucred
		cr, inner = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		if inner == nil {
			uid = cr.Uid
		}
	})
	if err != nil {
		return 0, err
	}
	return uid, inner
}

func HealthEndpoint() string                           { return DefaultEndpoint() }
func ServeHelper(ctx context.Context, o Options) error { return Serve(ctx, o) }
