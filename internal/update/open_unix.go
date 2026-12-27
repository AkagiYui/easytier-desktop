//go:build linux || darwin

package update

import (
	"errors"
	"os"
	"syscall"
)

// openRegular cannot block on a FIFO or follow a final symlink supplied by a package author.
func openRegular(path string, max int64) (*os.File, error) {
	f, e := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if e != nil {
		return nil, e
	}
	st, e := f.Stat()
	if e != nil {
		f.Close()
		return nil, e
	}
	if !st.Mode().IsRegular() || st.Size() < 0 || st.Size() > max {
		f.Close()
		return nil, errors.New("nonregular or oversized package file")
	}
	return f, nil
}
