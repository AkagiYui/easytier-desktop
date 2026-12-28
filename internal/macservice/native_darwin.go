//go:build darwin && cgo

// Package macservice owns registration and the launchd activation socket.
// The root process only accepts the signed GUI in its own app bundle.
package macservice

/*
#cgo CFLAGS: -mmacosx-version-min=13.0
#cgo LDFLAGS: -framework Foundation -framework ServiceManagement -framework Security -lbsm
#include <stdlib.h>
int et_status(void);
int et_register(int remove);
void et_settings(void);
int et_listener(int *fd);
int et_peer(int fd, int *pid, unsigned int *uid);
int et_check_bundle(void);
*/
import "C"

import (
	"errors"
	"fmt"
	"net"
	"os"
	"syscall"
)

type Status int

const (
	NotRegistered Status = iota
	Enabled
	RequiresApproval
	NotFound
)

func State() Status { return Status(C.et_status()) }
func OpenSettings() { C.et_settings() }
func CheckBundle() error {
	if rc := C.et_check_bundle(); rc != 0 {
		return fmt.Errorf("无法验证应用与内置网络组件的签名（%d），请使用已签名的完整应用。", rc)
	}
	return nil
}
func changeRegistration(remove bool) error {
	var mode C.int
	if remove {
		mode = 1
	}
	if code := C.et_register(mode); code != 0 {
		return fmt.Errorf("macOS 无法更新网络组件注册（%d）。请从「应用程序」打开已公证的应用。", code)
	}
	return nil
}

func listener() (*net.UnixListener, error) {
	var fd C.int
	if rc := C.et_listener(&fd); rc != 0 {
		return nil, syscall.Errno(rc)
	}
	f := os.NewFile(uintptr(fd), "Session")
	defer f.Close()
	ln, err := net.FileListener(f)
	if err != nil {
		return nil, err
	}
	u, ok := ln.(*net.UnixListener)
	if !ok {
		ln.Close()
		return nil, errors.New("invalid launchd socket")
	}
	u.SetUnlinkOnClose(false)
	return u, nil
}

func verifyPeer(conn *net.UnixConn) (int, uint32, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return 0, 0, err
	}
	var pid, rc C.int
	var uid C.uint
	err = raw.Control(func(fd uintptr) { rc = C.et_peer(C.int(fd), &pid, &uid) })
	if err != nil {
		return 0, 0, err
	}
	if rc != 0 || pid < 2 || uid == 0 {
		return 0, 0, fmt.Errorf("unverified desktop process (%d)", rc)
	}
	return int(pid), uint32(uid), nil
}
