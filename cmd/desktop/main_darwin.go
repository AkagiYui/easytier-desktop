//go:build darwin

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"easytier.desktop/internal/macservice"
	desktop "easytier.desktop/ui"
	"github.com/egoist/mygo"
)

func helperPath() (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	path := filepath.Join(filepath.Dir(self), "..", "Helpers", "EasyTierHelper")
	if st, err := os.Lstat(path); err != nil || !st.Mode().IsRegular() || st.Mode()&0111 == 0 {
		return "", errors.New("内置网络组件不完整，请重新解压应用。")
	}
	return path, nil
}

func main() {
	mygo.App.SetName("EasyTier Desktop")
	path, err := helperPath()
	if len(os.Args) == 2 && os.Args[1] == "--self-test" {
		if err == nil && os.Getenv("EASYTIER_VERIFY_SIGNING") == "1" {
			err = macservice.CheckSignedPeer()
			if err == nil {
				fmt.Println("PASS signed network component and desktop audit token, SMAppService status", macservice.State())
			}
		}
		if err == nil {
			cmd := exec.Command(path, "--self-test")
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			err = cmd.Run()
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("PASS embedded helper and authenticated macOS Core/CLI (no TUN)")
		return
	}
	if os.Geteuid() == 0 || !mygo.App.RequestSingleInstanceLock() {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mygo.App.WhenReady(func() {
		var state macservice.Status
		if err == nil && (strings.HasPrefix(path, "/Volumes/") || strings.Contains(path, "/AppTranslocation/")) {
			err = errors.New("请先将 EasyTier Desktop 拖入「应用程序」，再从那里打开以授权网络组件。")
		}
		if err == nil {
			state, err = macservice.Prepare(path)
		}
		if err != nil {
			mygo.Dialog.Error("EasyTier Desktop", err.Error())
			mygo.App.Quit()
			return
		}
		link := macservice.NewLink()
		app := desktop.Open(link, false)
		if state == macservice.RequiresApproval {
			app.ShowNetworkApproval(macservice.OpenSettings)
		}
		go func() {
			if state == macservice.RequiresApproval {
				for macservice.State() != macservice.Enabled {
					select {
					case <-ctx.Done():
						return
					case <-time.After(time.Second):
					}
				}
				app.NetworkApproved()
			}
			if e := link.Run(ctx); e != nil && ctx.Err() == nil {
				app.HelperFailed(e.Error())
			}
		}()
	})
	if err = mygo.App.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
