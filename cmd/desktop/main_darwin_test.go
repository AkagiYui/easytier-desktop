package main

import (
	"easytier.desktop/internal/macservice"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOnDemandNetworkComponent(t *testing.T) {
	plist, err := os.ReadFile(filepath.Join("../../packaging/macos", macservice.Plist))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"<key>BundleProgram</key>", "Contents/Helpers/EasyTierHelper", "<key>Session</key>", "/var/run/com.easytier.desktop.network.sock"} {
		if !strings.Contains(string(plist), key) {
			t.Fatal("missing", key)
		}
	}
	for _, key := range []string{"RunAtLoad", "KeepAlive", "ProgramArguments"} {
		if strings.Contains(string(plist), key) {
			t.Fatal("unexpected daemon launch setting", key)
		}
	}
}
