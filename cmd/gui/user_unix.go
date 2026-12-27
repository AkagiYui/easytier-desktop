//go:build !windows

package main

import "os"

// isElevated prevents the interface from being launched as root.
func isElevated() bool { return os.Geteuid() == 0 }
