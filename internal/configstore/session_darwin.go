//go:build darwin

package configstore

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"os"
	"path/filepath"
	"strconv"

	"easytier.desktop/internal/platform"
)

// The key stays in a root-only directory, outside the replaceable app bundle.
func OpenSession(uid uint32) (*Store, error) {
	if os.Geteuid() != 0 || uid == 0 {
		return nil, ErrStorage
	}
	base := filepath.Join("/private/var/db", ProfileRoot)
	dir := filepath.Join(base, strconv.FormatUint(uint64(uid), 10))
	if err := platform.SecureDirectory(filepath.Dir(base)); err != nil {
		return nil, err
	}
	for _, d := range []string{base, dir} {
		if err := os.Mkdir(d, 0700); err != nil && !os.IsExist(err) {
			return nil, err
		}
		if err := platform.SecurePrivatePath(d); err != nil {
			return nil, err
		}
	}
	return initializeSession(dir, func() (*Store, error) { return openMacStore(dir) },
		legacySession(filepath.Dir(base), filepath.Base(dir), openMacStore),
		serviceImport(platform.SystemPaths(), platform.Operator{UID: uid}))
}

func openMacStore(dir string) (*Store, error) {
	path := filepath.Join(dir, "networks.dat")
	keypath := filepath.Join(dir, "storage.key")
	info, err := os.Lstat(keypath)
	var key []byte
	switch {
	case os.IsNotExist(err):
		if _, e := os.Lstat(path); !os.IsNotExist(e) {
			return nil, ErrStorage
		}
		key = make([]byte, 32)
		defer clear(key)
		if _, err = rand.Read(key); err != nil {
			return nil, err
		}
		if err = AtomicWrite(keypath, key); err != nil {
			return nil, err
		}
	case err != nil || !info.Mode().IsRegular() || info.Size() != 32 || !PrivatePermissions(keypath, info):
		return nil, ErrStorage
	default:
		key, err = os.ReadFile(keypath)
		if err != nil {
			return nil, err
		}
		defer clear(key)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	aad := []byte("EasyTierDesktop/macOS/v1/" + filepath.Base(dir))
	return openEncrypted(path, func(data []byte, seal bool) ([]byte, error) {
		if seal {
			return aead.Seal(nil, nil, data, aad), nil
		}
		return aead.Open(nil, nil, data, aad)
	})
}
