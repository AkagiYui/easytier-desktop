//go:build linux

// EasyTier Desktop Helper is installed as the one independent system service.
package main

import (
	"bytes"
	"context"
	"easytier.desktop/internal/ipc"
	"easytier.desktop/internal/platform"
	"easytier.desktop/internal/service"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

func main() {
	if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "Helper does not accept runtime paths or commands")
		os.Exit(2)
	}
	if err := platform.RunService(run); err != nil {
		fmt.Fprintln(os.Stderr, "Helper unavailable:", err)
		os.Exit(1)
	}
}
func run(ctx context.Context) error {
	paths := platform.SystemPaths()
	b, err := platform.SecureOperator(paths.Operator)
	if err != nil {
		return err
	}
	var operator platform.Operator
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err = d.Decode(&operator); err != nil {
		return err
	}
	if err = os.MkdirAll(paths.State, 0700); err != nil {
		return err
	}
	if err = os.MkdirAll(paths.Runtime, 0755); err != nil {
		return err
	}
	if err = platform.SecureDirectory(paths.State); err != nil {
		return err
	}
	if err = platform.SecureDirectory(paths.Runtime); err != nil {
		return err
	}
	s, err := service.New(service.Options{StateDir: paths.State, BinaryDir: paths.Binaries, Trusted: true})
	if err != nil {
		return err
	}
	defer s.Close()
	endpoint := ipc.DefaultEndpoint()
	if runtime.GOOS != "windows" && filepath.IsAbs(endpoint) {
		if st, e := os.Lstat(endpoint); e == nil {
			if st.Mode()&os.ModeSocket == 0 {
				return errors.New("unexpected object at IPC endpoint")
			}
			c, e := net.DialTimeout("unix", endpoint, time.Second)
			if e == nil {
				c.Close()
				return errors.New("live Helper endpoint already exists")
			}
			if e = os.Remove(endpoint); e != nil {
				return e
			}
		}
	}
	return ipc.ServeHelper(ctx, ipc.Options{Endpoint: endpoint, AllowedUID: operator.UID, AllowedSID: operator.SID, Handler: s.Handle})
}
