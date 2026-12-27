//go:build linux

// EasyTier Desktop is an ordinary-user native interface to the system Helper.
package main

import (
	"log"

	"easytier.desktop/internal/ipc"
	desktop "easytier.desktop/ui"
	"github.com/egoist/mygo"
)

// testEndpoint can only be set in a deliberately built integration-test binary.
// Release builds leave this empty and use the platform's fixed endpoint.
var testEndpoint string

func main() {
	if isElevated() {
		log.Fatal("请以普通用户身份运行桌面程序；系统服务由安装程序管理。")
	}
	endpoint := ipc.DefaultEndpoint()
	if testEndpoint != "" {
		endpoint = testEndpoint
	}
	mygo.App.SetName("EasyTier Desktop")
	mygo.App.WhenReady(func() { desktop.Open(ipc.New(endpoint), testEndpoint != "") })
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
