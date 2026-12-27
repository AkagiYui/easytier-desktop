//go:build windows

package configstore

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"easytier.desktop/internal/platform"
	"golang.org/x/sys/windows"
)

// Machine DPAPI makes the database independent of the UAC credential.
// Only SYSTEM and Administrators may access the ciphertext. Partition by
// the verified desktop SID even when UAC used a different administrator.
func OpenSession(base, desktopSID string) (*Store, error) {
	sid, err := windows.StringToSid(desktopSID)
	if err != nil || !sid.IsValid() || sid.String() != desktopSID {
		return nil, errors.New("invalid desktop SID")
	}
	dir := filepath.Join(base, ProfileRoot)
	for _, path := range []string{dir, filepath.Join(dir, desktopSID)} {
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			if err := platform.CreateProtectedDirectory(path, false); err != nil {
				return nil, err
			}
		} else if err != nil {
			return nil, err
		}
		if err := platform.SecurePrivatePath(path); err != nil {
			return nil, err
		}
	}
	dir = filepath.Join(dir, desktopSID)
	read := func(dir, entropy string) (*Store, error) {
		return openEncrypted(filepath.Join(dir, "networks.dat"), func(b []byte, seal bool) ([]byte, error) {
			return dpapi(b, []byte(entropy+desktopSID), seal)
		})
	}
	sources := []storeSource{legacySession(base, desktopSID, func(dir string) (*Store, error) {
		return read(dir, "EasyTierDesktop/portable/v1/")
	})}
	if base == `C:\ProgramData` {
		sources = append(sources, serviceImport(platform.SystemPaths(), platform.Operator{SID: desktopSID}))
	}
	return initializeSession(dir, func() (*Store, error) { return read(dir, "EasyTierDesktop/Windows/v1/") }, sources...)
}

func dpapi(data, entropy []byte, seal bool) ([]byte, error) {
	if len(data) == 0 || len(entropy) == 0 {
		return nil, ErrStorage
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	context := windows.DataBlob{Size: uint32(len(entropy)), Data: &entropy[0]}
	var out windows.DataBlob
	var err error
	if seal {
		err = windows.CryptProtectData(&in, nil, &context, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN|windows.CRYPTPROTECT_LOCAL_MACHINE, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, &context, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	buf := unsafe.Slice(out.Data, out.Size)
	defer clear(buf)
	return bytes.Clone(buf), nil
}
