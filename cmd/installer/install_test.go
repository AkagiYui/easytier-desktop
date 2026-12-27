//go:build linux

package main

import (
	"testing"
)

func TestFiniteInstallerActionsRejectPathsAndExtraArguments(t *testing.T) {
	for _, args := range [][]string{nil, {"/bin/sh"}, {"install"}, {"install", "1000", "/tmp/payload"}, {"upgrade", "/tmp/bundle"}, {"repair", "--shell"}, {"recover", "/tmp/state"}, {"uninstall", "--command=cmd"}, {"purge;echo"}, {"launch", "/tmp/helper"}} {
		if _, _, e := parseAction(args); e == nil {
			t.Fatalf("accepted unrestricted args %q", args)
		}
	}
	for _, a := range []string{"upgrade", "repair", "recover", "launch", "preflight", "uninstall", "purge"} {
		if got, id, e := parseAction([]string{a}); e != nil || got != a || id != "" {
			t.Fatalf("valid fixed action %s: %v", a, e)
		}
	}
}
