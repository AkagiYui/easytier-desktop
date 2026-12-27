//go:build windows

package ipc

import (
	"context"
	"errors"
	"fmt"
	"net"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

// Portable sessions use a fresh pipe for one GUI/Helper pair. Each end pins
// the other process while holding a handle to prevent PID reuse.
func sessionEndpoint(nonce [16]byte) string {
	return `\\.\pipe\EasyTierDesktop-Portable-` + fmt.Sprintf("%x", nonce)
}

func checkPeer(c net.Conn, want uint32, query func(windows.Handle, *uint32) error) error {
	f, ok := c.(interface{ Fd() uintptr })
	if !ok || want == 0 {
		return errors.New("missing portable process identity")
	}
	var actual uint32
	if err := query(windows.Handle(f.Fd()), &actual); err != nil {
		return err
	}
	if actual != want {
		return errors.New("unexpected portable process identity")
	}
	return nil
}

func NewPortable(nonce [16]byte, helperPID uint32, helper windows.Handle) *Client {
	return &Client{endpoint: sessionEndpoint(nonce), connect: func(ctx context.Context, addr string) (net.Conn, error) {
		if status, err := windows.WaitForSingleObject(helper, 0); err == nil && status == windows.WAIT_OBJECT_0 {
			return nil, errors.New("PORTABLE_HELPER_EXITED")
		}
		c, err := winio.DialPipeAccess(ctx, addr, windows.GENERIC_READ|windows.FILE_WRITE_DATA)
		if err != nil {
			return nil, err
		}
		if err = checkPeer(c, helperPID, windows.GetNamedPipeServerProcessId); err != nil {
			c.Close()
			return nil, err
		}
		return c, nil
	}}
}

func ServePortable(ctx context.Context, nonce [16]byte, guiPID uint32, opts Options) error {
	sid, err := windows.StringToSid(opts.AllowedSID)
	if err != nil {
		return err
	}
	// The medium-integrity GUI may write data but cannot add pipe instances.
	acl := "D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;0x12008b;;;" + sid.String() + ")S:(ML;;NW;;;ME)"
	ln, err := winio.ListenPipe(sessionEndpoint(nonce), &winio.PipeConfig{SecurityDescriptor: acl, InputBufferSize: MaxMessage, OutputBufferSize: MaxMessage})
	if err != nil {
		return err
	}
	return serveConnections(ctx, opts, ln, func(c net.Conn, _ Options) error {
		return checkPeer(c, guiPID, windows.GetNamedPipeClientProcessId)
	})
}
