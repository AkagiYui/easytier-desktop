//go:build linux || darwin

package ipc

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
)

func listen(opts Options) (net.Listener, func(), error) {
	dir := filepath.Dir(opts.Endpoint)
	st, err := os.Lstat(dir)
	if err != nil {
		return nil, nil, err
	}
	if !st.IsDir() || st.Mode()&0022 != 0 {
		return nil, nil, errors.New("unsafe socket parent")
	}
	if _, err = os.Lstat(opts.Endpoint); err == nil {
		return nil, nil, errors.New("endpoint already exists; service supervisor must clean stale endpoint")
	}
	if !os.IsNotExist(err) {
		return nil, nil, err
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: opts.Endpoint, Net: "unix"})
	if err != nil {
		return nil, nil, err
	}
	fail := func(e error) (net.Listener, func(), error) { ln.Close(); os.Remove(opts.Endpoint); return nil, nil, e }
	if err = os.Chmod(opts.Endpoint, 0600); err != nil {
		return fail(err)
	}
	if os.Geteuid() == 0 {
		if err = os.Chown(opts.Endpoint, int(opts.AllowedUID), -1); err != nil {
			return fail(err)
		}
	} else if uint32(os.Geteuid()) != opts.AllowedUID {
		return fail(errors.New("cannot authorize different UID without root"))
	}
	return ln, func() { ln.Close(); os.Remove(opts.Endpoint) }, nil
}
func authorize(c net.Conn, o Options) error {
	uid, err := peerUID(c)
	if err != nil {
		return err
	}
	if uid != 0 && uid != o.AllowedUID {
		return errors.New("UNAUTHORIZED")
	}
	return nil
}
func dial(ctx context.Context, endpoint string) (net.Conn, error) {
	c, err := localConnection(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	uid, err := peerUID(c)
	if err != nil || uid != 0 && uid != uint32(os.Geteuid()) {
		c.Close()
		return nil, errors.New("untrusted Helper peer identity")
	}
	return c, nil
}

// New constructs a local Helper client.
func New(endpoint string) *Client { return &Client{endpoint: endpoint, connect: dial} }

// Serve accepts at most 32 active requests and authorizes before reading bytes.
func Serve(ctx context.Context, opts Options) error {
	if opts.Handler == nil {
		return errors.New("missing IPC handler")
	}
	ln, cleanup, err := listen(opts)
	if err != nil {
		return err
	}
	defer cleanup()
	return serveConnections(ctx, opts, ln, authorize)
}
