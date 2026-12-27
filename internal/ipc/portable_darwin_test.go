//go:build darwin && portable

package ipc

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"easytier.desktop/internal/protocol"
	"golang.org/x/sys/unix"
)

func TestMacSession(t *testing.T) {
	pid := os.Getpid()
	parent, e := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if e != nil || parent.Eproc.Ucred.Uid != uint32(os.Geteuid()) || int(parent.Proc.P_pid) != pid {
		t.Fatal("invalid session owner", e)
	}
	for _, allowed := range []int{pid, pid + 1} {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		path := filepath.Join(t.TempDir(), "mac.sock")
		result := make(chan error, 1)
		go func() {
			result <- ServePortable(ctx, allowed, Options{AllowedUID: uint32(os.Geteuid()), Endpoint: path, Handler: func(_ context.Context, r protocol.Request) protocol.Response {
				return protocol.Response{ID: r.ID, Result: true}
			}})
		}()
		for i := 0; i < 100; i++ {
			if _, e := os.Stat(path); e == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		var ok bool
		err := New(path).Call(ctx, "Hello", struct{}{}, &ok)
		if (err == nil && ok) != (allowed == pid) {
			t.Errorf("peer pid check %v: %v", allowed, err)
		}
		if os.Geteuid() != 0 && NewPortable(path, nil).Call(ctx, "Hello", struct{}{}, nil) == nil {
			t.Error("accepted non-root network helper")
		}
		cancel()
		if err := <-result; err != nil {
			t.Fatal(err)
		}
	}
}
