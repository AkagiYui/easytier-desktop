//go:build windows || darwin

package configstore

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"

	"easytier.desktop/internal/platform"
)

// Previous storage is an import source only. Once initialized, neither a bad
// database nor an empty profile list can cause an older copy to be reopened.
const oldProfileRoot = "EasyTierDesktopPortable"
const ProfileRoot = "EasyTierDesktop"

type storeSource func() (*Store, error)

func initializeSession(dir string, current storeSource, sources ...storeSource) (*Store, error) {
	db := filepath.Join(dir, "networks.dat")
	stamp := filepath.Join(dir, "initialized")
	_, err := os.Lstat(db)
	if err == nil {
		s, e := current()
		if e != nil {
			return nil, e
		}
		// A crash after publishing the database may have interrupted the
		// final marker write. Complete it without reopening any import source.
		if _, e = os.Lstat(stamp); os.IsNotExist(e) {
			e = AtomicWrite(stamp, []byte("1\n"))
		}
		if e != nil {
			return nil, e
		}
		return s, nil
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	if _, e := os.Lstat(stamp); !os.IsNotExist(e) {
		return nil, ErrStorage
	}
	// Validate every source before creating any destination key.
	var imports []*Store
	for _, read := range sources {
		src, e := read()
		if e != nil {
			return nil, e
		}
		if src != nil {
			imports = append(imports, src)
		}
	}
	dst, e := current()
	if e != nil {
		return nil, e
	}
	for _, src := range imports {
		for id, p := range src.profiles {
			if p.Revision == 0 {
				return nil, ErrStorage
			}
			if old, exists := dst.profiles[id]; exists && (!reflect.DeepEqual(old, p) || dst.secrets[id] != src.secrets[id] || dst.secrets[keyName(id)] != src.secrets[keyName(id)]) {
				return nil, errors.New("两份旧配置存在同一标识的不同内容，原文件均已保留")
			}
			dst.profiles[id] = p
		}
		for k, v := range src.secrets {
			dst.secrets[k] = v
		}
	}
	if e = dst.persist(dst.profiles, dst.secrets); e != nil {
		return nil, e
	}
	// Reopen through the platform's real decryptor before accepting the result.
	check, e := current()
	if e != nil {
		return nil, e
	}
	if !reflect.DeepEqual(check.profiles, dst.profiles) || !reflect.DeepEqual(check.secrets, dst.secrets) {
		return nil, ErrStorage
	}
	if e = AtomicWrite(stamp, []byte("1\n")); e != nil {
		return nil, e
	}
	return check, nil
}

func legacySession(base, user string, read func(string) (*Store, error)) storeSource {
	return func() (*Store, error) {
		dir := filepath.Join(base, oldProfileRoot, user)
		for _, path := range []string{filepath.Dir(dir), dir, filepath.Join(dir, "networks.dat")} {
			if _, err := os.Lstat(path); os.IsNotExist(err) {
				return nil, nil
			} else if err != nil {
				return nil, err
			}
			if err := platform.SecurePrivatePath(path); err != nil {
				return nil, err
			}
		}
		return read(dir)
	}
}

// The retired system service allowed exactly one operator. Never copy a
// machine-wide store into a different user's account.
func serviceImport(paths platform.Paths, owner platform.Operator) storeSource {
	return func() (*Store, error) {
		if _, err := os.Lstat(paths.Operator); os.IsNotExist(err) {
			return nil, nil
		} else if err != nil {
			return nil, err
		}
		if err := platform.SecurePath(paths.Operator); err != nil {
			return nil, err
		}
		var registered platform.Operator
		if err := readJSON(paths.Operator, &registered); err != nil {
			return nil, err
		}
		if registered != owner {
			return nil, nil
		}
		if _, err := os.Lstat(paths.State); os.IsNotExist(err) {
			return nil, nil
		} else if err != nil {
			return nil, err
		}
		if err := platform.SecurePrivatePath(paths.State); err != nil {
			return nil, err
		}
		return New(paths.State)
	}
}
