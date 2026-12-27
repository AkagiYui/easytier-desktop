//go:build windows && traytest

package desktop

import (
	"golang.org/x/sys/windows"
	"os"
)

func interactiveDesktop() bool {
	var session uint32
	if err := windows.ProcessIdToSessionId(uint32(os.Getpid()), &session); err != nil {
		panic(err)
	}
	return session != 0
}
