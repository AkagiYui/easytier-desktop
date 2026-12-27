//go:build windows

package coreadapter

import (
	"errors"
	"os"
)

func trustedOwner(info os.FileInfo) error {
	return errors.New("Windows binary ACL trust verification pending; production launch disabled")
}
