package main

import (
	"easytier.desktop/internal/version"
	"testing"
)

func TestLoginMigration(t *testing.T) {
	exe := `D:\Apps\EasyTier-Desktop-` + version.Desktop + "-Windows-x64.exe"
	old := `"D:\Apps\EasyTier-Desktop-0.2.0-Windows-x64-Portable.exe" --mygo-opened-at-login`
	if next := updatedLoginCommand(old, exe); next != `"`+exe+loginSuffix {
		t.Fatal(next)
	}
	for _, prev := range []string{"", old + " --custom", `"D:\Apps\EasyTier Desktop.exe" --mygo-opened-at-login`, `"C:\Apps\EasyTier-Desktop-0.2.0-Windows-x64.exe" --mygo-opened-at-login`, `"` + exe + loginSuffix} {
		if updatedLoginCommand(prev, exe) != "" {
			t.Fatal("unexpected login change", prev)
		}
	}
}
