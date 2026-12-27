package configstore

import (
	"easytier.desktop/internal/platform"
	"os"
	"runtime"
)

// PrivatePermissions checks native data confidentiality; Unix ownership is enforced separately at the production state root.
func PrivatePermissions(path string, info os.FileInfo) bool {
	if runtime.GOOS == "windows" {
		return platform.SecurePrivatePath(path) == nil
	}
	return info.Mode().Perm()&0077 == 0
}
