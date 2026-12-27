package update

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
)

func TestPublisherSignaturePinsChecksumManifest(t *testing.T) {
	pub, priv, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	d := t.TempDir()
	b := []byte("trusted-checksums\n")
	os.WriteFile(filepath.Join(d, "SHA256SUMS"), b, 0600)
	os.WriteFile(filepath.Join(d, "SHA256SUMS.sig"), ed25519.Sign(priv, b), 0600)
	if e = VerifySignature(d, pub); e != nil {
		t.Fatal(e)
	}
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	if VerifySignature(d, other) == nil {
		t.Fatal("different publisher accepted")
	}
	if VerifySignature(d, nil) == nil {
		t.Fatal("unconfigured trust accepted")
	}
	os.WriteFile(filepath.Join(d, "SHA256SUMS"), []byte("tampered"), 0600)
	if VerifySignature(d, pub) == nil {
		t.Fatal("modified manifest accepted")
	}
}
func TestMetadataBoundedAndSymlinkRejected(t *testing.T) {
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "large"), make([]byte, 65), 0600)
	if _, e := readRegular(filepath.Join(d, "large"), 64); e == nil {
		t.Fatal("oversize metadata accepted")
	}
	if e := os.Symlink(filepath.Join(d, "large"), filepath.Join(d, "link")); e == nil {
		if _, e = readRegular(filepath.Join(d, "link"), 100); e == nil {
			t.Fatal("symlink followed")
		}
	}
}

func TestPersonalWindowsBundle(t *testing.T) {
	root := t.TempDir()
	bundle(t, root, "0.1.0", false)
	for _, name := range []string{"installer", "desktop", "helper", "healthcheck", "cli", "core"} {
		p := filepath.Join(root, "bin", "easytier-"+name)
		if err := os.Rename(p, p+".exe"); err != nil {
			t.Fatal(err)
		}
	}
	write := func(rel string, b []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, rel), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("manifest.json", []byte(`{"product_version":"0.1.0","config_schema":1,"target":"windows-amd64","channel":"personal","core_flavor":"rpc-auth-v1","release_ready":false}`))
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sign := func() {
		checksums(t, root)
		sums, err := os.ReadFile(filepath.Join(root, "SHA256SUMS"))
		if err != nil {
			t.Fatal(err)
		}
		write("SHA256SUMS.sig", ed25519.Sign(priv, sums))
	}
	sign()
	if VerifyPersonalBundle(root, pub) == nil {
		t.Fatal("missing Wintun accepted")
	}
	if err = os.Remove(filepath.Join(root, "SHA256SUMS.sig")); err != nil {
		t.Fatal(err)
	}
	write("bin/wintun.dll", []byte("driver"))
	sign()
	if err = VerifyPersonalBundle(root, pub); err != nil {
		t.Fatal(err)
	}
	if VerifyBundle(root) == nil || VerifyPersonalBundle(root, nil) == nil || VerifyPersonalBundle(root, make([]byte, 32)) == nil {
		t.Fatal("personal build accepted without the right key")
	}
	base := t.TempDir()
	m := Manager{InstallDir: filepath.Join(base, "app"), StateDir: filepath.Join(base, "state"), WorkDir: filepath.Join(base, "update"), Hooks: Hooks{PersonalKey: pub}}
	if err = m.Apply(root); err != nil {
		t.Fatal(err)
	}
	if err = VerifyPersonalBundle(m.InstallDir, pub); err != nil {
		t.Fatal(err)
	}
	write("bin/wintun.dll", []byte("tampered"))
	if VerifyPersonalBundle(root, pub) == nil {
		t.Fatal("modified Wintun accepted")
	}
}
