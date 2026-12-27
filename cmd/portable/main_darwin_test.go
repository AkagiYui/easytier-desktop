//go:build darwin && portable

package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Exercise the staging shell as a normal user, with an inert stand-in and a
// disposable test directory. It must never run a changed copy.
func TestMacStage(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "EasyTier's Desktop Helper")
	script := []byte("#!/bin/sh\n[ $# -eq 2 ] && echo verified\n")
	if err := os.WriteFile(exe, script, 0700); err != nil {
		t.Fatal(err)
	}
	old := helperSHA256
	defer func() { helperSHA256 = old }()
	helperSHA256 = fmt.Sprintf("%x", sha256.Sum256(script))
	cmd := strings.Replace(launchCommand(exe, strings.Repeat("a", 32)), "/private/var/db/et-launch.", "./et-launch.", 1)
	cmd = strings.Replace(cmd, "cd /\n", "", 1)
	run := func() (string, error) {
		stage := exec.Command("/bin/sh", "-c", cmd)
		stage.Dir = dir
		b, e := stage.CombinedOutput()
		return strings.TrimSpace(string(b)), e
	}
	if out, e := run(); e != nil || out != "verified" {
		t.Fatal(out, e)
	}
	if err := os.WriteFile(exe, []byte("#!/bin/sh\necho changed\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if out, e := run(); e == nil || out != "" {
		t.Fatal("ran changed helper", out, e)
	}
	if entries, e := os.ReadDir(dir); e != nil || len(entries) != 1 {
		t.Fatal("staging cleanup failed")
	}
}
