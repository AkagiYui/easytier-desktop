//go:build darwin

package configstore

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"easytier.desktop/internal/domain"
)

func TestMacEncryptedStore(t *testing.T) {
	dir := t.TempDir()
	s, err := openMacStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	const key = "local-test-dummy-password"
	p, err := s.Save(domain.Profile{Name: "desktop test profile", NetworkName: "local-test", DHCP: true}, key, 0)
	if err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, "networks.dat")
	data, err := os.ReadFile(db)
	if err != nil || bytes.Contains(data, []byte(key)) || bytes.Contains(data, []byte(p.Name)) {
		t.Fatal("database not protected", err)
	}
	s, err = openMacStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, secret, err := s.Get(p.ID)
	if err != nil || secret != key || !p.HasSecret {
		t.Fatal("reopen failed")
	}
	if p.Autoconnect {
		t.Fatal("autoconnect must be opt-in")
	}
	p, err = s.SetAutoconnect(p.ID, true, p.Revision)
	if err != nil {
		t.Fatal(err)
	}
	p.Features.Portal = domain.Portal{Enabled: true, Listen: "127.0.0.1:51820"}
	p.Hostname = "edited"
	p, err = s.Save(p, "", p.Revision)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := s.Keys(p)
	if err != nil || keys.Portal == "" {
		t.Fatal("missing private key")
	}
	data, err = os.ReadFile(db)
	if err != nil || bytes.Contains(data, []byte(keys.Portal)) {
		t.Fatal("portal key protection")
	}
	s, err = openMacStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.Keys(p)
	if err != nil || saved.Portal != keys.Portal {
		t.Fatal("portal key persistence")
	}
	p, secret, err = s.Get(p.ID)
	if err != nil || secret != key || p.Hostname != "edited" || !p.Autoconnect {
		t.Fatal("edit failed")
	}
	if err = s.Delete(p.ID, p.Revision); err != nil {
		t.Fatal(err)
	}
	s, err = openMacStore(dir)
	if err != nil || len(s.List()) != 0 {
		t.Fatal("delete failed")
	}
	if err = AtomicWrite(db, []byte("broken file")); err != nil {
		t.Fatal(err)
	}
	if _, err = openMacStore(dir); err == nil {
		t.Fatal("accepted corrupt storage")
	}
}

func TestMacMigration(t *testing.T) {
	oldDir, newDir := t.TempDir(), t.TempDir()
	openOld := func() (*Store, error) { return openMacStore(oldDir) }
	openNew := func() (*Store, error) { return openMacStore(newDir) }
	verifyMigration(t, oldDir, newDir, openOld, openNew, func() (*Store, error) { return initializeSession(newDir, openNew, openOld) })
}
