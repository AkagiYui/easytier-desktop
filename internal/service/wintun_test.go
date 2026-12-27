package service

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"easytier.desktop/internal/configstore"
	"easytier.desktop/internal/domain"
)

func TestWintunReport(t *testing.T) {
	for _, line := range []string{
		"ERROR wintun::log: WinTun: Timed out waiting for device query",
		"ERROR wintun::log: WinTun: Failed to find matching adapter name",
		"ERROR wintun::log: " + strings.Replace(adapterProblem, "0xC00002F0", "0xC0000022", 1),
		"ERROR CORE: " + adapterProblem, "Failed to create adapter", "Win32=2",
	} {
		var r adapterReport
		r.observe(line)
		if r.failed.Load() {
			t.Fatal(line)
		}
	}
	var r adapterReport
	r.observe("2026-12-27T15:42:38.623Z ERROR wintun::log: " + adapterProblem + ": 系统找不到指定的文件。 (Code 0x00000002)")
	if !r.failed.Load() {
		t.Fatal("missed AddDevice diagnostic")
	}
}

func TestWintunRecovery(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := configstore.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := store.Save(domain.Profile{Name: "unit", NetworkName: "unit", DHCP: true}, "unit-test-secret", 0)
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.Save(domain.Profile{Name: "second", NetworkName: "other", DHCP: true}, "other-test-secret", 0)
	if err != nil {
		t.Fatal(err)
	}
	log := func(string, string) {}
	denied := errors.New("access denied")
	for _, tc := range []struct {
		first, second error
		calls         int
		cancel        bool
	}{
		{denied, nil, 1, false}, {errAdapterIdentity, errAdapterIdentity, 2, false}, {errAdapterIdentity, denied, 2, false}, {errAdapterIdentity, nil, 1, true}, {nil, nil, 1, false},
	} {
		ctx, cancel := context.WithCancel(t.Context())
		calls := 0
		result := withAdapterRecovery(ctx, store, profile.ID, func(seed string) error {
			calls++
			if tc.cancel {
				cancel()
			}
			if calls == 1 {
				return tc.first
			}
			return tc.second
		}, log)
		cancel()
		want := tc.first
		if tc.calls == 2 {
			want = tc.second
		}
		if tc.cancel {
			want = context.Canceled
		}
		if !errors.Is(result, want) || calls != tc.calls || store.AdapterSeed(profile.ID) != profile.ID {
			t.Fatal(tc, result, calls)
		}
	}
	var replacement string
	err = withAdapterRecovery(t.Context(), store, profile.ID, func(seed string) error {
		if seed == profile.ID {
			return errAdapterIdentity
		}
		replacement = seed
		_, e := store.SetAutoconnect(profile.ID, true, profile.Revision)
		return e
	}, log)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := configstore.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, k, err := reopened.Get(profile.ID)
	if err != nil || !p.Autoconnect || p.Revision != profile.Revision+1 || k != "unit-test-secret" || !configstore.ValidID(replacement) || reopened.AdapterSeed(p.ID) != replacement || reopened.AdapterSeed(other.ID) != other.ID {
		t.Fatal("identity, profile isolation or metadata changed", err)
	}
}
