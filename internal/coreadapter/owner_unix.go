//go:build !windows

package coreadapter

import (
	"errors"
	"os"
	"syscall"
)

func trustedOwner(info os.FileInfo) error {
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok || s.Uid != 0 {
		return errors.New("protected binary path must be owned by root")
	}
	return nil
}
