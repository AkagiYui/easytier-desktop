//go:build windows || darwin

package configstore

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"easytier.desktop/internal/domain"
)

func verifyMigration(t *testing.T, oldDir, newDir string, openOld, openNew storeSource, migrate storeSource) {
	t.Helper()
	old, err := openOld()
	if err != nil {
		t.Fatal(err)
	}
	p, err := old.Save(domain.Profile{Name: "测试网络", NetworkName: "test-migration", DHCP: true, Features: domain.Features{Portal: domain.Portal{Enabled: true, Listen: "127.0.0.1:51820"}}}, "dummy-test-password", 0)
	if err != nil {
		t.Fatal(err)
	}
	p, err = old.SetAutoconnect(p.ID, true, p.Revision)
	if err != nil {
		t.Fatal(err)
	}
	oldPath := filepath.Join(oldDir, "networks.dat")
	db := filepath.Join(newDir, "networks.dat")
	before, err := os.ReadFile(oldPath)
	if err != nil {
		t.Fatal(err)
	}
	// A broken source must not produce an empty replacement database.
	if err := AtomicWrite(oldPath, []byte("broken")); err != nil {
		t.Fatal(err)
	}
	if _, e := migrate(); e == nil {
		t.Fatal("accepted corrupt source")
	}
	if _, e := os.Stat(db); !os.IsNotExist(e) {
		t.Fatal("bad source published")
	}
	if err := AtomicWrite(oldPath, before); err != nil {
		t.Fatal(err)
	}
	dst, err := migrate()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(dst.secrets, old.secrets) || !reflect.DeepEqual(dst.profiles, old.profiles) {
		t.Fatal("migration changed values")
	}
	after, err := os.ReadFile(oldPath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("source changed")
	}
	data, err := os.ReadFile(db)
	if err != nil || bytes.Contains(data, []byte("dummy-test-password")) || bytes.Equal(before, data) {
		t.Fatal("not resealed")
	}
	seed := NewID()
	if err = dst.RememberAdapter(p.ID, seed); err != nil {
		t.Fatal(err)
	}
	// Simulate an interruption between committing the new database and
	// writing the marker. Even a corrupt old source must now be ignored.
	stamp := filepath.Join(newDir, "initialized")
	if err = os.Remove(stamp); err != nil {
		t.Fatal(err)
	}
	if err = AtomicWrite(oldPath, []byte("broken")); err != nil {
		t.Fatal(err)
	}
	dst, err = migrate()
	if err != nil || dst.AdapterSeed(p.ID) != seed {
		t.Fatal("missing recovered adapter", err)
	}
	if _, err = os.Stat(stamp); err != nil {
		t.Fatal("missing migration marker", err)
	}
	if err = AtomicWrite(oldPath, before); err != nil {
		t.Fatal(err)
	}
	dst, err = openNew()
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := dst.Get(p.ID)
	if err != nil || got.Revision != p.Revision || !got.Autoconnect {
		t.Fatal("changed revision or autoconnect")
	}
	if err = dst.Delete(p.ID, p.Revision); err != nil {
		t.Fatal(err)
	}
	dst, err = migrate()
	if err != nil || len(dst.List()) != 0 || dst.AdapterSeed(p.ID) != p.ID {
		t.Fatal("deleted profile restored", err)
	}
	if err = AtomicWrite(db, []byte("broken")); err != nil {
		t.Fatal(err)
	}
	if _, err = migrate(); err == nil {
		t.Fatal("reopened backup despite corrupt destination")
	}
	if err = os.Remove(db); err != nil {
		t.Fatal(err)
	}
	if _, err = migrate(); err == nil {
		t.Fatal("reopened backup despite missing destination")
	}
}
