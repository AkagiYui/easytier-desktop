//go:build windows

package main

import "golang.org/x/sys/windows"

// isElevated rejects a Windows process running with an elevated token.
func isElevated() bool { return windows.GetCurrentProcessToken().IsElevated() }
