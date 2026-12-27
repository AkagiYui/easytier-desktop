//go:build windows || darwin

package configstore

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"

	"easytier.desktop/internal/domain"
)

// Desktop sessions commit a single authenticated file for profiles and keys.
func openEncrypted(path string, protect func([]byte, bool) ([]byte, error)) (*Store, error) {
	s := &Store{dir: filepath.Dir(path), profiles: map[string]domain.Profile{}, secrets: map[string]string{}}
	s.commitProtected = func(meta, keys []byte) error {
		// Both halves become visible in one atomic rename. No plaintext
		// generations, recovery files, logs or last-session state live here.
		plain, err := json.Marshal(struct{ Profiles, Secrets json.RawMessage }{meta, keys})
		if err != nil {
			return err
		}
		defer clear(plain)
		blob, err := protect(plain, true)
		if err != nil {
			return err
		}
		if len(blob) > 2<<20 {
			return ErrStorage
		}
		verified, err := protect(blob, false)
		defer clear(verified)
		if err != nil || !bytes.Equal(plain, verified) {
			return ErrStorage
		}
		return AtomicWrite(path, blob)
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 2<<20 || !PrivatePermissions(path, info) {
		return nil, ErrStorage
	}
	blob, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	plain, err := protect(blob, false)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	var data struct {
		Profiles disk
		Secrets  map[string]string
	}
	dec := json.NewDecoder(bytes.NewReader(plain))
	dec.DisallowUnknownFields()
	if dec.Decode(&data) != nil || dec.Decode(new(any)) != io.EOF {
		return nil, ErrStorage
	}
	meta, keys := data.Profiles, data.Secrets
	if meta.Schema != 1 || meta.Profiles == nil || keys == nil || len(meta.Profiles) > 64 || !validSecrets(meta.Profiles, keys) {
		return nil, ErrStorage
	}
	for id, p := range meta.Profiles {
		if id != p.ID || !ValidID(id) || p.Revision == 0 || Validate(p, keys[id]) != nil {
			return nil, ErrStorage
		}
		p.HasSecret = true
		s.profiles[id] = p
	}
	for id, seed := range meta.Adapters {
		if _, ok := meta.Profiles[id]; !ok || !ValidID(seed) {
			return nil, ErrStorage
		}
	}
	s.adapters = meta.Adapters
	s.secrets = keys
	return s, nil
}
