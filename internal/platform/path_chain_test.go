package platform

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestDesktopDirectoryBoundary(t *testing.T) {
	// Model a drive whose root ACL triggered the reported failure.
	volume := string(filepath.Separator)
	anchor := filepath.Join(volume, "ProgramData")
	session := filepath.Join(anchor, "EasyTier-test")
	bin := filepath.Join(session, "bin")
	file := filepath.Join(bin, "easytier-core.exe")
	reject := errors.New("untrusted write access")
	for _, tc := range []struct {
		name, path, pinned, blocked string
		wantErr                     bool
	}{
		{"session ignores unrelated drive ACL", file, anchor, volume, false},
		{"session checks container", file, anchor, anchor, true},
		{"session checks session", file, anchor, session, true},
		{"session checks bin", file, anchor, bin, true},
		{"session checks file", file, anchor, file, true},
		{"installed checks drive", file, "", volume, true},
		{"similar prefix is outside anchor", filepath.Join(volume, "ProgramData-old", "bin"), anchor, volume, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seen := 0
			err := checkPathChain(tc.path, tc.pinned, true, func(path string, strict bool) error {
				if strict != (seen == 0) {
					t.Fatalf("wrong ACL mode for %q", path)
				}
				seen++
				if path == tc.blocked {
					return reject
				}
				return nil
			})
			if errors.Is(err, reject) != tc.wantErr {
				t.Fatalf("got %v", err)
			}
			if !tc.wantErr && seen != 4 {
				t.Fatalf("checked %d entries instead of four", seen)
			}
		})
	}
}
