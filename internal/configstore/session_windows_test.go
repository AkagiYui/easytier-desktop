package configstore

import (
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"easytier.desktop/internal/platform"
	"golang.org/x/sys/windows"
)

func TestWindowsMigration(t *testing.T) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("requires isolated elevated Windows session")
	}
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_DEFAULT, &token); err != nil {
		t.Fatal(err)
	}
	defer token.Close()
	admin, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		t.Fatal(err)
	}
	owner := struct{ Owner *windows.SID }{admin}
	if err = windows.SetTokenInformation(token, windows.TokenOwner, (*byte)(unsafe.Pointer(&owner)), uint32(unsafe.Sizeof(owner))); err != nil {
		t.Fatal(err)
	}
	base, release, err := platform.PinSessionBase()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	root := filepath.Join(base, "EasyTierMigration-"+NewID())
	if err = platform.CreateProtectedDirectory(root, false); err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sid := user.User.Sid.String()
	oldDir := filepath.Join(root, oldProfileRoot, sid)
	for _, p := range []string{filepath.Dir(oldDir), oldDir} {
		if err = platform.CreateProtectedDirectory(p, false); err != nil {
			t.Fatal(err)
		}
	}
	src := func() (*Store, error) {
		return openEncrypted(filepath.Join(oldDir, "networks.dat"), func(b []byte, seal bool) ([]byte, error) {
			return dpapi(b, []byte("EasyTierDesktop/portable/v1/"+sid), seal)
		})
	}
	dst := func() (*Store, error) { return OpenSession(root, sid) }
	verifyMigration(t, oldDir, filepath.Join(root, ProfileRoot, sid), src, dst, dst)
}
