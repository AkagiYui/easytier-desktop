//go:build windows && portable

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"easytier.desktop/internal/configstore"
	"easytier.desktop/internal/domain"
	"easytier.desktop/internal/platform"
	"golang.org/x/sys/windows"
)

// Dedicated throwaway root; no production profile or network is opened.
func TestPortableRestart(t *testing.T) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("requires elevated test session")
	}
	if err := setOwner(); err != nil {
		t.Fatal(err)
	}
	base, release, err := platform.PinPortableBase()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	id := os.Getenv("ET_TEST_STORE_ID")
	if id == "" {
		id = configstore.NewID()
		root := filepath.Join(base, "EasyTierStorageTest-"+id)
		if err := platform.CreateProtectedDirectory(root, false); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := os.RemoveAll(root); err != nil {
				t.Error(err)
			}
		}()
		for _, step := range []string{"create", "edit", "delete", "verify"} {
			cmd := exec.Command(os.Args[0], "-test.run=^TestPortableRestart$")
			cmd.Env = append(os.Environ(), "ET_TEST_STORE_ID="+id, "ET_TEST_STORE_STEP="+step)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s: %s %v", step, out, err)
			}
			t.Log("separate process passed", step)
		}
		return
	}
	if !configstore.ValidID(id) {
		t.Fatal("bad test ID")
	}
	root := filepath.Join(base, "EasyTierStorageTest-"+id)
	if err := platform.SecurePrivatePath(root); err != nil {
		t.Fatal(err)
	}
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sid := u.User.Sid.String()
	db := filepath.Join(root, "EasyTierDesktopPortable", sid, "networks.dat")
	s, err := configstore.OpenPortable(root, sid)
	if err != nil {
		t.Fatal(err)
	}
	step := os.Getenv("ET_TEST_STORE_STEP")
	list := s.List()
	const secret = "test-key-for-reopen-only"
	switch step {
	case "create":
		p := domain.Profile{Name: "portable-test", NetworkName: "test-isolated", Hostname: "device", Peers: []string{"tcp://127.0.0.1:11010"}, DHCP: true}
		if _, err = s.Save(p, secret, 0); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(db)
		if err != nil || len(b) == 0 || bytes.Contains(b, []byte(secret)) || bytes.Contains(b, []byte(p.Name)) {
			t.Fatal("plaintext or missing database", err)
		}
		other, err := configstore.OpenPortable(root, "S-1-5-18")
		if err != nil || len(other.List()) != 0 {
			t.Fatal("identity isolation", err)
		}
	case "edit", "delete":
		if len(list) != 1 {
			t.Fatal("missing saved network")
		}
		p, key, err := s.Get(list[0].ID)
		if err != nil || key != secret || !p.HasSecret || !p.DHCP || len(p.Peers) != 1 || p.Autoconnect != (step == "delete") {
			t.Fatal("lost state", err)
		}
		if step == "edit" {
			p, err = s.SetAutoconnect(p.ID, true, p.Revision)
			if err != nil {
				t.Fatal(err)
			}
			p.Hostname = "edited"
			if _, err = s.Save(p, "", p.Revision); err != nil {
				t.Fatal(err)
			}
		} else {
			if p.Hostname != "edited" || p.Revision != 3 {
				t.Fatal("lost edit")
			}
			if err = s.Delete(p.ID, p.Revision); err != nil {
				t.Fatal(err)
			}
		}
	case "verify":
		if len(list) != 0 {
			t.Fatal("deleted network restored")
		}
		bad := []byte("invalid encrypted database")
		if err = configstore.AtomicWrite(db, bad); err != nil {
			t.Fatal(err)
		}
		if _, err = configstore.OpenPortable(root, sid); err == nil {
			t.Fatal("corrupt data accepted")
		}
		b, _ := os.ReadFile(db)
		if !bytes.Equal(b, bad) {
			t.Fatal("corrupt file overwritten")
		}
	default:
		t.Fatal("unexpected step")
	}
}
