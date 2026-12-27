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
