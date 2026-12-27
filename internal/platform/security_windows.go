//go:build windows

package platform

import (
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"sync/atomic"
	"unsafe"
)

const portableBase = `C:\ProgramData`

// Only set while the portable helper holds the directory handle. Installed
// applications continue to walk to the volume root.
var portableBasePinned atomic.Bool

// SecureDirectory validates both directory ownership and every ancestor's path-replacement rights.
func SecureDirectory(path string) error {
	st, e := os.Lstat(path)
	if e != nil {
		return e
	}
	if !st.IsDir() {
		return errors.New("expected protected directory")
	}
	return SecurePath(path)
}

// SecurePath rejects reparse points, null DACLs, unsafe owners and untrusted write access.
func SecurePath(path string) error { return securePath(path, true) }

// SecureContainer permits non-destructive creation rights on OS-owned ancestors, but rejects replacement rights.
func SecureContainer(path string) error { return securePath(path, false) }
func securePath(path string, strictLeaf bool) error {
	path = filepath.Clean(path)
	if !filepath.IsAbs(path) {
		return errors.New("privileged path must be absolute")
	}
	anchor := ""
	if portableBasePinned.Load() {
		anchor = portableBase
	}
	return checkPathChain(path, anchor, strictLeaf, checkPathEntry)
}

func checkPathEntry(path string, leaf bool) error {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return e
	}
	attrs, e := windows.GetFileAttributes(p)
	if e != nil {
		return e
	}
	if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return errors.New("reparse point in privileged path")
	}
	sd, e := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if e != nil {
		return e
	}
	if sd == nil {
		return fmt.Errorf("%s 缺少安全描述符", path)
	}
	owner, _, e := sd.Owner()
	if e != nil || owner == nil || !trustedSID(owner) {
		return errors.New("untrusted privileged-path owner")
	}
	acl, _, e := sd.DACL()
	if e != nil || acl == nil {
		return errors.New("missing protected DACL")
	}
	danger := uint32(windows.WRITE_DAC | windows.WRITE_OWNER | windows.DELETE | windows.GENERIC_WRITE | windows.GENERIC_ALL | 0x40 /* FILE_DELETE_CHILD */)
	if leaf {
		danger |= windows.FILE_WRITE_DATA | windows.FILE_APPEND_DATA | windows.FILE_WRITE_EA | windows.FILE_WRITE_ATTRIBUTES
	}
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if e = windows.GetAce(acl, i, &ace); e != nil {
			return e
		}
		if ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 {
			continue
		}
		if ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return errors.New("unsupported ACE in privileged path")
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if uint32(ace.Mask)&danger != 0 && !trustedSID(sid) {
			return fmt.Errorf("目录或文件权限不安全：%s（SID %s，权限 0x%08x）", path, sid.String(), uint32(ace.Mask))
		}
	}
	return nil
}
func trustedSID(s *windows.SID) bool {
	return s.IsWellKnown(windows.WinLocalSystemSid) || s.IsWellKnown(windows.WinBuiltinAdministratorsSid) || s.String() == "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"
}

// ProtectPath applies a non-inheriting System/Admin ACL; program files optionally permit user read/execute.
func ProtectPath(path string, public bool) error {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return e
	}
	attrs, e := windows.GetFileAttributes(p)
	if e != nil {
		return e
	}
	if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return errors.New("refusing to apply ACL through reparse point")
	}
	flags := ""
	if attrs&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
		flags = "OICI"
	}
	sddl := "O:BAG:BAD:P(A;" + flags + ";FA;;;SY)(A;" + flags + ";FA;;;BA)"
	if public {
		sddl += "(A;" + flags + ";GRGX;;;BU)"
	}
	sd, e := windows.SecurityDescriptorFromString(sddl)
	if e != nil {
		return e
	}
	owner, _, e := sd.Owner()
	if e != nil {
		return e
	}
	acl, _, e := sd.DACL()
	if e != nil {
		return e
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, owner, nil, acl, nil)
}

// SecurePrivatePath also rejects read access and inherited grants to non-service principals.
func SecurePrivatePath(path string) error {
	if e := SecurePath(path); e != nil {
		return e
	}
	sd, e := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if e != nil {
		return e
	}
	acl, _, e := sd.DACL()
	if e != nil || acl == nil {
		return errors.New("private path requires explicit DACL")
	}
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if e = windows.GetAce(acl, i, &ace); e != nil {
			return e
		}
		if ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return errors.New("unsupported private-path ACE")
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if ace.Mask != 0 && !sid.IsWellKnown(windows.WinLocalSystemSid) && !sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) {
			return errors.New("private path grants access outside System/Admin")
		}
	}
	return nil
}

// CreateProtectedDirectory sets ownership and DACL atomically; existing paths are validated
// before any ACL change, so pre-opened handles from an unsafe prior owner cannot be legitimized.
func CreateProtectedDirectory(path string, public bool) error {
	if _, e := os.Lstat(path); e == nil {
		if e = SecureDirectory(path); e != nil {
			return e
		}
		return ProtectPath(path, public)
	} else if !os.IsNotExist(e) {
		return e
	}
	sddl := "O:BAG:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
	if public {
		sddl += "(A;OICI;GRGX;;;BU)"
	}
	sd, e := windows.SecurityDescriptorFromString(sddl)
	if e != nil {
		return e
	}
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return e
	}
	sa := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	if e = windows.CreateDirectory(p, &sa); e != nil {
		if errors.Is(e, windows.ERROR_ALREADY_EXISTS) {
			return SecureDirectory(path)
		}
		return e
	}
	return SecureDirectory(path)
}
