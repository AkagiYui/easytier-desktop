//go:build darwin

package macservice

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"

	"easytier.desktop/internal/configstore"
	"easytier.desktop/internal/ipc"
	"golang.org/x/sys/unix"
)

const socketPath = "/var/run/com.easytier.desktop.network.sock"
const Plist = "com.easytier.desktop.network.plist"

// One connection is a lifetime lease, never an RPC endpoint. launchd holds the
// listening socket. No client-supplied PID, path or command is accepted.
func Serve(ctx context.Context, start func(context.Context, int, uint32, string) error) error {
	ln, err := listener()
	if err != nil {
		return err
	}
	defer ln.Close()
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()
	if err = ln.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return err
	}
	for {
		conn, err := ln.AcceptUnix()
		if err != nil {
			if errors.Is(err, os.ErrDeadlineExceeded) || ctx.Err() != nil {
				return nil
			}
			return err
		}
		pid, uid, err := verifyPeer(conn)
		if err != nil {
			conn.Close()
			continue
		}
		defer conn.Close()
		return supervise(ctx, conn, pid, uid, start)
	}
}

func supervise(ctx context.Context, conn net.Conn, pid int, uid uint32, start func(context.Context, int, uint32, string) error) error {
	parent, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(parent.Proc.P_pid) != pid || parent.Eproc.Ucred.Uid != uid {
		return errors.New("无法验证桌面会话")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Disconnection is immediate even when macOS has not yet reaped the GUI.
	go func() {
		var b [1]byte
		_, _ = conn.Read(b[:])
		cancel()
	}()
	go func() {
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				now, e := unix.SysctlKinfoProc("kern.proc.pid", pid)
				if e != nil || now.Proc.P_starttime != parent.Proc.P_starttime || now.Eproc.Ucred.Uid != uid {
					cancel()
					return
				}
			}
		}
	}()
	id := configstore.NewID()
	if _, err = io.WriteString(conn, id); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return nil
	}
	return start(ctx, pid, uid, filepath.Join("/private/var/db", "et-"+id))
}

// Link is resolved once, after user approval. Existing UI calls can wait
// without blocking the AppKit thread or spawning further network processes.
type Link struct {
	ready  chan struct{}
	client *ipc.Client
}

func NewLink() *Link { return &Link{ready: make(chan struct{})} }
func (l *Link) Call(ctx context.Context, method string, params, result any) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-l.ready:
		if l.client == nil {
			return errors.New("HELPER_EXITED")
		}
		return l.client.Call(ctx, method, params, result)
	}
}

func connect(ctx context.Context) (net.Conn, error) {
	for {
		var info unix.Stat_t
		err := unix.Lstat(socketPath, &info)
		if err == nil {
			if info.Uid != 0 || info.Mode&unix.S_IFMT != unix.S_IFSOCK {
				return nil, errors.New("不可信的网络组件套接字")
			}
			conn, e := (&net.Dialer{}).DialContext(ctx, "unix", socketPath)
			if e == nil {
				return conn, nil
			}
			err = e
		}
		if !errors.Is(err, unix.ENOENT) && !errors.Is(err, unix.ECONNREFUSED) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}

func (l *Link) Run(ctx context.Context) error {
	defer func() {
		if l.client == nil {
			close(l.ready)
		}
	}()
	startup, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	c, err := connect(startup)
	if err != nil {
		return fmt.Errorf("无法连接 macOS 网络组件，请检查「登录项与扩展」中的后台权限。%w", err)
	}
	defer c.Close()
	detach := context.AfterFunc(ctx, func() { c.Close() })
	defer detach()
	deadline, _ := startup.Deadline()
	_ = c.SetReadDeadline(deadline)
	var id [32]byte
	if _, err = io.ReadFull(c, id[:]); err != nil || !configstore.ValidID(string(id[:])) {
		return errors.New("网络组件未接受连接，请确认其他账户已退出应用，并检查应用签名。")
	}
	_ = c.SetReadDeadline(time.Time{})
	stop()
	exited := make(chan struct{})
	defer close(exited)
	l.client = ipc.NewSession(filepath.Join("/private/var/db", "et-"+string(id[:]), "helper.sock"), exited)
	close(l.ready)
	var b [1]byte
	_, _ = c.Read(b[:])
	if ctx.Err() != nil {
		return nil
	}
	return errors.New("网络组件已停止，请重新打开应用。")
}

// CheckSignedPeer exercises the production audit-token and signing checks
// without registering a daemon, opening a profile or requiring root.
func CheckSignedPeer() error {
	if err := CheckBundle(); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("/private/tmp", "et-peer-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	addr := &net.UnixAddr{Name: filepath.Join(dir, "test.sock"), Net: "unix"}
	ln, err := net.ListenUnix("unix", addr)
	if err != nil {
		return err
	}
	defer ln.Close()
	c, err := net.DialUnix("unix", nil, addr)
	if err != nil {
		return err
	}
	defer c.Close()
	peer, err := ln.AcceptUnix()
	if err != nil {
		return err
	}
	defer peer.Close()
	pid, uid, err := verifyPeer(peer)
	if err != nil {
		return err
	}
	if pid != os.Getpid() || uid != uint32(os.Geteuid()) {
		return errors.New("session peer mismatch")
	}
	return nil
}
