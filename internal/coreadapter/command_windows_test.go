//go:build windows

package coreadapter

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Run the test executable as a console child via the same launcher used
// for Core and CLI. Check the actual Win32 console, not only creation flags.
func TestWindowsBackgroundCommand(t *testing.T) {
	if os.Getenv("EASYTIER_TEST_CONSOLE_CHILD") == "1" {
		h, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleWindow").Call()
		if h != 0 {
			t.Fatal("child has a console window")
		}
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	a := &Adapter{dir: filepath.Dir(exe)}
	for _, verb := range []string{"--check-config", "node", "peer", "stats"} {
		t.Run(verb, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			cmd := a.command(ctx, exe, "-test.run=^TestWindowsBackgroundCommand$", "--", verb)
			if cmd.SysProcAttr == nil || cmd.SysProcAttr.CreationFlags&windows.CREATE_NO_WINDOW == 0 {
				t.Fatal("missing CREATE_NO_WINDOW")
			}
			cmd.Env = append(cmd.Env, "EASYTIER_TEST_CONSOLE_CHILD=1")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("child: %v %s", err, out)
			}
		})
	}
}
