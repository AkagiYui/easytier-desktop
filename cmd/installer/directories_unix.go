//go:build linux || darwin

package main

import (
	"easytier.desktop/internal/platform"
	"os"
	"path/filepath"
)

// ensureUnixDirectory validates every existing ancestor before changing any permission.
func ensureUnixDirectory(path string, mode os.FileMode) error {
	path = filepath.Clean(path)
	if _, e := os.Lstat(path); e == nil {
		if e = platform.SecureDirectory(path); e != nil {
			return e
		}
		return os.Chmod(path, mode)
	} else if !os.IsNotExist(e) {
		return e
	}
	parent := filepath.Dir(path)
	if e := ensureUnixDirectoryExisting(parent); e != nil {
		return e
	}
	if e := os.Mkdir(path, mode); e != nil {
		if os.IsExist(e) {
			return platform.SecureDirectory(path)
		}
		return e
	}
	return platform.SecureDirectory(path)
}
func ensureUnixDirectoryExisting(path string) error {
	if _, e := os.Lstat(path); e == nil {
		return platform.SecureDirectory(path)
	} else if !os.IsNotExist(e) {
		return e
	}
	if e := ensureUnixDirectoryExisting(filepath.Dir(path)); e != nil {
		return e
	}
	if e := os.Mkdir(path, 0755); e != nil && !os.IsExist(e) {
		return e
	}
	return platform.SecureDirectory(path)
}
