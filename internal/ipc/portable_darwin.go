//go:build darwin && portable

package ipc

import (
	"context"
	"errors"
	"golang.org/x/sys/unix"
	"net"
)

// Only a root-owned server on the per-launch socket can receive profiles.
func NewPortable(endpoint string, exited <-chan struct{}) *Client {
	return &Client{endpoint: endpoint, connect: func(ctx context.Context, path string) (net.Conn, error) {
		select {
		case <-exited:
			return nil, errors.New("PORTABLE_HELPER_EXITED")
		default:
		}
		c, err := localConnection(ctx, path)
		if err != nil {
			return nil, err
		}
		if uid, e := peerUID(c); e != nil || uid != 0 {
			c.Close()
			return nil, errors.New("UNAUTHORIZED")
		}
		return c, nil
	}}
}

func ServePortable(ctx context.Context, pid int, opts Options) error {
	ln, cleanup, err := listen(opts)
	if err != nil {
		return err
	}
	defer cleanup()
	return serveConnections(ctx, opts, ln, func(c net.Conn, o Options) error {
		uid, err := peerUID(c)
		if err != nil || uid != o.AllowedUID {
			return errors.New("UNAUTHORIZED")
		}
		raw, err := c.(*net.UnixConn).SyscallConn()
		if err != nil {
			return err
		}
		var actual int
		var inner error
		err = raw.Control(func(fd uintptr) {
			actual, inner = unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID)
		})
		if err != nil || inner != nil || actual != pid {
			return errors.New("UNAUTHORIZED")
		}
		return nil
	})
}
