package main

import (
	"path/filepath"
	"regexp"
	"strings"

	"easytier.desktop/internal/version"
	"golang.org/x/sys/windows/registry"
)

const loginSuffix = `" --mygo-opened-at-login`

// A single-file upgrade changes the version in the filename. Never take
// ownership from an installed copy, another directory, or a custom command.
func updatedLoginCommand(previous, exe string) string {
	if !strings.EqualFold(filepath.Base(exe), "EasyTier-Desktop-"+version.Desktop+"-Windows-x64.exe") {
		return ""
	}
	old, ok := strings.CutPrefix(previous, `"`)
	if !ok {
		return ""
	}
	old, ok = strings.CutSuffix(old, loginSuffix)
	if !ok || !filepath.IsAbs(old) || !strings.EqualFold(filepath.Dir(old), filepath.Dir(exe)) || strings.EqualFold(old, exe) {
		return ""
	}
	if !regexp.MustCompile(`(?i)^EasyTier-Desktop-[0-9]+\.[0-9]+\.[0-9]+-Windows-x64(-Portable)?\.exe$`).MatchString(filepath.Base(old)) {
		return ""
	}
	return `"` + exe + loginSuffix
}

// Update only an existing login preference. Leave StartupApproved alone so
// that disabling the item in Task Manager survives an application upgrade.
func migrateLoginItem(exe string) error {
	const name = "EasyTier Desktop"
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Run`, registry.QUERY_VALUE|registry.SET_VALUE)
	if err == registry.ErrNotExist {
		return nil
	}
	if err != nil {
		return err
	}
	defer k.Close()
	old, kind, err := k.GetStringValue(name)
	if err == registry.ErrNotExist {
		return nil
	}
	if err != nil {
		return err
	}
	if next := updatedLoginCommand(old, exe); kind == registry.SZ && next != "" {
		return k.SetStringValue(name, next)
	}
	return nil
}
