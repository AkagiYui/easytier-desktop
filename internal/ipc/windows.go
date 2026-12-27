//go:build windows

package ipc

import (
	"context"
	"easytier.desktop/internal/protocol"
	"errors"
	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
	"net"
)

// DefaultEndpoint is local-only and protected by an explicit pipe ACL.
func DefaultEndpoint() string { return `\\.\pipe\EasyTierDesktop-v1` }

// An elevated installer may run under a different account than the GUI.
// Its pipe can only answer Hello, never mutate profiles or networks.
func HealthEndpoint() string { return DefaultEndpoint() + "-health" }
func ServeHelper(ctx context.Context, o Options) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 2)
	health := Options{Endpoint: HealthEndpoint(), AllowedSID: "S-1-5-32-544", Handler: func(ctx context.Context, r protocol.Request) protocol.Response {
		if r.Method != "Hello" {
			return protocol.Response{ID: r.ID, Error: &protocol.Error{Code: "UNAUTHORIZED", Message: "health checks only"}}
		}
		return o.Handler(ctx, r)
	}}
	go func() { done <- Serve(ctx, o) }()
	go func() { done <- Serve(ctx, health) }()
	err := <-done
	cancel()
	return errors.Join(err, <-done)
}
func listen(o Options) (net.Listener, func(), error) {
	if o.Endpoint != DefaultEndpoint() && o.Endpoint != HealthEndpoint() {
		return nil, nil, errors.New("nonstandard pipe endpoint forbidden")
	}
	sid, err := windows.StringToSid(o.AllowedSID)
	if err != nil {
		return nil, nil, err
	}
	canonical := sid.String()
	if !sid.IsValid() {
		return nil, nil, errors.New("invalid operator SID")
	}
	ln, err := winio.ListenPipe(o.Endpoint, &winio.PipeConfig{SecurityDescriptor: "D:P(A;;GA;;;SY)(A;;0x12008b;;;" + canonical + ")", InputBufferSize: MaxMessage, OutputBufferSize: MaxMessage})
	if err != nil {
		return nil, nil, err
	}
	return ln, func() { ln.Close() }, nil
}

// Pipe access checks are enforced by the kernel before the connection is accepted.
func authorize(c net.Conn, o Options) error { return nil }
func dial(ctx context.Context, endpoint string) (net.Conn, error) {
	if endpoint != DefaultEndpoint() && endpoint != HealthEndpoint() {
		return nil, errors.New("remote or nonstandard pipe forbidden")
	}
	c, err := winio.DialPipeAccess(ctx, endpoint, windows.GENERIC_READ|windows.FILE_WRITE_DATA)
	if err != nil {
		return nil, err
	}
	if err = verifyServer(c); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// verifyServer rejects pipe squatting before the client transmits any secret.
func verifyServer(c net.Conn) error {
	f, ok := c.(interface{ Fd() uintptr })
	if !ok {
		return errors.New("cannot verify pipe server")
	}
	var pid uint32
	if err := windows.GetNamedPipeServerProcessId(windows.Handle(f.Fd()), &pid); err != nil {
		return err
	}
	// Ordinary users cannot generally open the access token of a SYSTEM process.
	// Compare the kernel pipe PID against the service registered with SCM instead.
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return err
	}
	defer windows.CloseServiceHandle(scm)
	name, _ := windows.UTF16PtrFromString("EasyTierDesktop")
	h, err := windows.OpenService(scm, name, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return err
	}
	service := mgr.Service{Name: "EasyTierDesktop", Handle: h}
	defer service.Close()
	status, err := service.Query()
	if err != nil {
		return err
	}
	if pid == 0 || status.ProcessId != pid || status.State != svc.Running {
		return errors.New("pipe server is not the running EasyTier service")
	}
	return nil
}
