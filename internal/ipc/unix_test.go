//go:build linux || darwin

package ipc

import (
	"context"
	"easytier.desktop/internal/protocol"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func startServer(t *testing.T, uid uint32, handler func(context.Context, protocol.Request) protocol.Response) (string, func()) {
	t.Helper()
	endpoint := filepath.Join(t.TempDir(), "helper.sock")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, Options{Endpoint: endpoint, AllowedUID: uid, Handler: handler}) }()
	for i := 0; i < 100; i++ {
		if _, e := os.Stat(endpoint); e == nil {
			return endpoint, func() {
				cancel()
				select {
				case e := <-done:
					if e != nil {
						t.Error(e)
					}
				case <-time.After(time.Second):
					t.Error("server did not shut down")
				}
			}
		}
		select {
		case e := <-done:
			cancel()
			t.Fatalf("server start: %v", e)
		default:
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	t.Fatal("socket not ready")
	return "", func() {}
}
func TestAuthorizedClientAndShutdown(t *testing.T) {
	p, close := startServer(t, uint32(os.Geteuid()), func(_ context.Context, r protocol.Request) protocol.Response {
		return protocol.Response{ID: r.ID, Result: map[string]any{"ok": true}}
	})
	defer close()
	var got struct {
		OK bool `json:"ok"`
	}
	if e := New(p).Call(context.Background(), "Hello", struct{}{}, &got); e != nil || !got.OK {
		t.Fatalf("%v %#v", e, got)
	}
}
func TestKernelPeerIdentityRejectsOtherOperator(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root is explicitly authorized; use nonroot integration harness")
	}
	endpoint := filepath.Join(t.TempDir(), "peer.sock")
	ln, err := net.Listen("unix", endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	done := make(chan error, 1)
	go func() {
		c, e := ln.Accept()
		if e != nil {
			done <- e
			return
		}
		defer c.Close()
		done <- authorize(c, Options{AllowedUID: uint32(os.Geteuid() + 1)})
	}()
	c, err := net.Dial("unix", endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("unauthorized OS peer identity accepted")
		}
	case <-time.After(time.Second):
		t.Fatal("peer credential lookup timed out")
	}
}
func TestEndpointCollisionDoesNotDeleteExistingSocket(t *testing.T) {
	p, close := startServer(t, uint32(os.Geteuid()), func(_ context.Context, r protocol.Request) protocol.Response {
		return protocol.Response{ID: r.ID, Result: true}
	})
	defer close()
	e := Serve(context.Background(), Options{Endpoint: p, AllowedUID: uint32(os.Geteuid()), Handler: func(context.Context, protocol.Request) protocol.Response { return protocol.Response{} }})
	if e == nil {
		t.Fatal("duplicate listener accepted")
	}
	var ok bool
	if e := New(p).Call(context.Background(), "Hello", nil, &ok); e != nil || !ok {
		t.Fatal("duplicate destroyed original endpoint")
	}
}
