//go:build windows

package update

import (
	"golang.org/x/sys/windows"
)

// MoveFileEx write-through orders replacement after flushed file content on Windows.
func durableRename(src, dst string) error {
	s, e := windows.UTF16PtrFromString(src)
	if e != nil {
		return e
	}
	d, e := windows.UTF16PtrFromString(dst)
	if e != nil {
		return e
	}
	return windows.MoveFileEx(s, d, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}

// Windows has no POSIX directory fsync; file FlushFileBuffers and write-through renames are used.
func syncDir(_ string) error { return nil }
