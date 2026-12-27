//go:build (windows || darwin) && traytest

package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

// Opt-in native smoke test. MyGo's event loop has to run on the main thread.
// No real helper, network, persisted profiles or administrative actions.
type trayTestClient struct {
	saved, restarted atomic.Bool
}

func (client *trayTestClient) Call(ctx context.Context, method string, params, out any) error {
	switch method {
	case "Hello":
		out.(*Hello).Major = 2
	case "Snapshot":
		*out.(*Snapshot) = peerExample().snapshot
	case "SaveProfile":
		if client.saved.Swap(true) {
			panic("duplicate save")
		}
		*out.(*json.RawMessage) = json.RawMessage(`{"profile":{"id":"test","revision":8}}`)
	case "RestartNetwork":
		b, _ := json.Marshal(params)
		var target struct {
			ID       string `json:"profile_id"`
			Revision int    `json:"expected_revision"`
		}
		if json.Unmarshal(b, &target) != nil || target.ID != "test" || target.Revision != 8 || !client.saved.Load() || client.restarted.Swap(true) {
			panic("restart without a fresh revision")
		}
		*out.(*json.RawMessage) = json.RawMessage(`{"operation_id":"restart"}`)
	case "WatchEvents":
		<-ctx.Done()
		return ctx.Err()
	}
	return nil
}

func TestMain(m *testing.M) {
	if os.Getenv("ET_TRAY_SMOKE") != "1" {
		os.Exit(m.Run())
	}
	interactive := interactiveDesktop()
	if !interactive {
		fmt.Println("SKIP physical visibility checks: session 0")
	}
	// Isolate launch settings from the user's real preferences.
	root, err := os.MkdirTemp("", "et-tray-test-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(root)
	if macPortable {
		os.Setenv("HOME", root)
	} else {
		os.Setenv("AppData", root)
	}
	dir, err := preferenceDirectory()
	if err != nil || writePreferenceJSON(filepath.Join(dir, "startup.json"), startupPreferences{Hidden: true}) != nil {
		panic("could not prepare hidden startup")
	}
	var a *App
	mygo.App.WhenReady(func() {
		client := &trayTestClient{}
		a = OpenPortable(client)
		time.AfterFunc(time.Second, func() {
			a.win.Update(func() {
				if !a.startup.Hidden || a.win.IsVisible() || a.foreground.Load() || a.tray == nil {
					panic("expected tray-only launch")
				}
				if macPortable && mygo.App.ActivationPolicy() != mygo.ActivationPolicyAccessory {
					panic("Dock should be hidden at launch")
				}
				fmt.Println("PASS hidden startup")
				a.showWindow()
				if a.tray == nil || !a.connected || (interactive && !a.win.IsVisible()) {
					panic("native window or icon failed: " + a.problem)
				}
				fmt.Println("PASS native window, icon and tooltip", a.trayTip)
				menu := a.trayMenu()
				a.tray.SetMenu(menu)
				b := a.tray.Bounds()
				if macPortable {
					a.win.Close()
					if a.confirmExit || a.tray == nil || mygo.App.ActivationPolicy() != mygo.ActivationPolicyAccessory {
						panic("close should leave only the menu bar item")
					}
					fmt.Println("PASS close without quit, Dock hidden")
				} else {
					a.performCaptionAction(trayButton)
				}
				if b.Width == 0 || b.Height == 0 {
					if (interactive && !a.win.IsVisible()) || a.problem == "" {
						panic("unreachable window")
					}
					fmt.Println("PASS no taskbar warning")
					a.win.Hide() // exercise underlying hide/show even without Explorer
				} else {
					fmt.Println("PASS notification area", b)
				}
				if (interactive && (a.win.IsVisible() || a.foreground.Load())) || a.ctx.Err() != nil {
					panic("background failed")
				}
				for _, item := range menu.Items() {
					if item.Label == "在线节点" {
						item.Click(item, nil)
					}
				}
				if macPortable && mygo.App.ActivationPolicy() != mygo.ActivationPolicyRegular {
					panic("Dock not restored")
				}
				if a.page != "nodes" || (interactive && !a.win.IsVisible()) || a.ctx.Err() != nil {
					panic("restore failed")
				}
				fmt.Println("PASS nodes menu callback and session lifetime")
				p := peerExample().profiles[0]
				p.Revision = 7
				p.DHCP = true
				a.edit(p)
				a.draft.Hostname = "test-device"
				if macPortable {
					a.win.Close()
					if a.confirmExit || a.win.IsVisible() || !a.dirty() || a.ctx.Err() != nil {
						panic("close did not retain draft in background")
					}
					for _, item := range menu.Items() {
						if item.Label == "显示主窗口" {
							item.Click(item, nil)
						}
					}
					if !a.win.IsVisible() || !a.dirty() || mygo.App.ActivationPolicy() != mygo.ActivationPolicyRegular {
						panic("menu bar did not restore draft and Dock")
					}
					fmt.Println("PASS menu bar restore, Dock and draft retained")
				} else {
					a.performCaptionAction(closeButton)
					if !a.confirmExit || a.ctx.Err() != nil || a.exitApproved || !a.dirty() {
						panic("close did not pause")
					}
					a.confirmExit = false
					fmt.Println("PASS window close pending confirmation, draft retained")
				}
				a.saveProfile(true)
				time.AfterFunc(time.Second, func() {
					a.win.Update(func() {
						if !client.restarted.Load() || a.editing || a.busy {
							panic("save and reconnect failed: " + a.problem)
						}
						fmt.Println("PASS save then restart with returned revision")
						if macPortable {
							a.win.Close()
						} else {
							a.win.Hide()
						}
						items := menu.Items()
						items[len(items)-1].Click(nil, nil)
						a.win.Update(func() {
							if macPortable && (!a.win.IsVisible() || mygo.App.ActivationPolicy() != mygo.ActivationPolicyRegular) {
								panic("background quit must show the confirmation window and Dock")
							}
							if !a.confirmExit || a.ctx.Err() != nil || a.exitApproved {
								panic("tray quit bypassed confirmation")
							}
							fmt.Println("PASS tray exit pending confirmation")
							a.acceptExit()
						})
					})
				})
			})
		})
	})
	if err := mygo.App.Run(); err != nil {
		panic(err)
	}
	if a == nil || !a.exitApproved || a.tray != nil || a.ctx.Err() == nil {
		panic("tray teardown failed")
	}
	fmt.Println("PASS exit and tray cleanup")
}
