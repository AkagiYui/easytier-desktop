package service

import (
	"context"
	"os"
	"testing"

	"easytier.desktop/internal/coreadapter"
)

func TestLocalRPCProbe(t *testing.T) {
	dir := os.Getenv("EASYTIER_TEST_AUTH_BIN")
	if dir == "" {
		t.Skip("needs locally built authenticated binaries")
	}
	a, err := coreadapter.New(dir, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if a.CanUseTUN() {
		t.Fatal("test pair authorized for TUN")
	}
	if err = ProbeLocalRPC(context.Background(), a, t.TempDir()); err != nil {
		t.Fatal(err)
	}
}

func TestNoTUNOnlyForIsolatedTests(t *testing.T) {
	for _, trusted := range []bool{true, false} {
		for _, noTun := range []bool{true, false} {
			s := Service{opts: Options{NoTUN: noTun, Trusted: trusted}}
			if s.tunReady() || s.startAllowed() != (noTun && !trusted) {
				t.Fatalf("unverified start trusted=%v noTUN=%v", trusted, noTun)
			}
		}
	}
}
