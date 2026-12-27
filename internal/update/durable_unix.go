//go:build linux || darwin

package update

import (
	"os"
)

func durableRename(src, dst string) error { return os.Rename(src, dst) }
func syncDir(p string) error {
	f, e := os.Open(p)
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}
