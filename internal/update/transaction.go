// Package update implements an administrator-only, whole-bundle filesystem transaction.
// It is intentionally absent from the GUI IPC API. Package authenticity must be established
// by the platform distribution/signing mechanism before this engine is invoked.
package update

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

// ErrRollbackBlocked retains journal and backups when the old/new service cannot stop safely.
var ErrRollbackBlocked = errors.New("rollback blocked; service stop failed and recovery data retained")

// Hooks are the installer-owned service operations; callers cannot supply commands via IPC.
type Hooks struct {
	PersonalKey         []byte // optional per-build public key, supplied by the Windows installer only
	Stop, Start, Health func() error
	Verify              func(string) error
	Prepared            func(string) error
}

// Manager keeps a durable rollback journal outside both application and state directories.
type Manager struct {
	InstallDir, StateDir, WorkDir string
	Hooks                         Hooks
}
type journal struct {
	Schema     int    `json:"schema_version"`
	Phase      string `json:"phase"`
	HadInstall bool   `json:"had_install"`
	HadState   bool   `json:"had_state"`
}

// VerifyBundle rejects incomplete, symlinked or unsigned-for-release candidate layouts.
// SHA256SUMS checks consistency, not authenticity; ReleaseReady is a release engineering gate.
func VerifyBundle(root string) error { return verifyBundle(root, nil) }

// VerifyPersonalBundle requires an independently pinned signing key. Personal builds
// are never marked release_ready and cannot be installed by the release installer.
func VerifyPersonalBundle(root string, key []byte) error {
	if len(key) != ed25519.PublicKeySize {
		return errors.New("personal signing key missing")
	}
	return verifyBundle(root, key)
}
func verifyBundle(root string, key []byte) error {
	b, err := readRegular(filepath.Join(root, "manifest.json"), 64<<10)
	if err != nil {
		return err
	}
	var meta struct {
		ReleaseReady   bool `json:"release_ready"`
		Channel        string
		Target         string
		CoreFlavor     string `json:"core_flavor"`
		ProductVersion string `json:"product_version"`
	}
	if err = json.Unmarshal(b, &meta); err != nil {
		return err
	}
	if key != nil {
		if meta.ReleaseReady || meta.Channel != "personal" || meta.Target != "windows-amd64" || meta.CoreFlavor != "rpc-auth-v1" {
			return errors.New("expected authenticated Windows personal build")
		}
		if err = VerifySignature(root, key); err != nil {
			return err
		}
	} else if !meta.ReleaseReady {
		return errors.New("SECURITY_BLOCKED: release gate is closed; Core RPC isolation and native platform acceptance are required")
	}
	if meta.ProductVersion == "" {
		return errors.New("missing product version")
	}
	f, err := openRegular(filepath.Join(root, "SHA256SUMS"), 2<<20)
	if err != nil {
		return err
	}
	defer f.Close()
	entries := map[string]string{}
	sc := bufio.NewScanner(io.LimitReader(f, 2<<20))
	for sc.Scan() {
		line := sc.Text()
		if len(line) < 67 || line[64:66] != "  " {
			return errors.New("invalid checksum manifest")
		}
		hash, name := line[:64], line[66:]
		if _, err = hex.DecodeString(hash); err != nil {
			return err
		}
		if path.IsAbs(name) || path.Clean(name) != name || strings.Contains(name, ":") || strings.Contains(name, "\\") || name == ".." || strings.HasPrefix(name, "../") || name == "SHA256SUMS" {
			return errors.New("unsafe checksum path")
		}
		if _, ok := entries[name]; ok {
			return errors.New("duplicate checksum path")
		}
		entries[name] = hash
	}
	if err = sc.Err(); err != nil {
		return err
	}
	required := []string{"manifest.json", "bin/manifest.json", "bin/easytier-installer", "bin/easytier-helper", "bin/easytier-core", "bin/easytier-cli", "bin/easytier-desktop", "bin/easytier-healthcheck"}
	if key != nil {
		if entries["bin/wintun.dll"] == "" {
			return errors.New("missing Windows TUN driver")
		}
		for _, n := range required[2:] {
			if entries[n+".exe"] == "" {
				return fmt.Errorf("missing Windows executable %s", n)
			}
		}
	}
	for _, n := range required {
		if entries[n] == "" && entries[n+".exe"] == "" {
			return fmt.Errorf("missing bundled file %s", n)
		}
	}
	seen := map[string]bool{}
	var total int64
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.Type()&os.ModeSymlink != 0 {
			return errors.New("bundle symlink forbidden")
		}
		if d.IsDir() {
			return nil
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		if !info.Mode().IsRegular() {
			return errors.New("nonregular bundle file")
		}
		total += info.Size()
		if total > 2<<30 {
			return errors.New("bundle size limit")
		}
		rel, e := filepath.Rel(root, path)
		if e != nil {
			return e
		}
		rel = filepath.ToSlash(rel)
		if rel == "SHA256SUMS" || rel == "SHA256SUMS.sig" {
			return nil
		}
		want, ok := entries[rel]
		if !ok {
			return fmt.Errorf("unlisted bundle file %s", rel)
		}
		f, e := openRegular(path, 2<<30)
		if e != nil {
			return e
		}
		h := sha256.New()
		_, e = io.Copy(h, io.LimitReader(f, info.Size()+1))
		f.Close()
		if e != nil {
			return e
		}
		if hex.EncodeToString(h.Sum(nil)) != want {
			return fmt.Errorf("checksum mismatch %s", rel)
		}
		seen[rel] = true
		return nil
	})
	if err != nil {
		return err
	}
	if len(seen) != len(entries) {
		return errors.New("checksum manifest lists missing files")
	}
	return nil
}

// Apply stages a fixed bundle, backs up protected state, and restores both on any failure.
// The caller must hold its OS service lock and stop concurrent configuration writers.
func (m *Manager) Apply(candidate string) error {
	if err := os.MkdirAll(m.WorkDir, 0700); err != nil {
		return err
	}
	if err := m.Recover(); err != nil {
		return err
	}
	stage := filepath.Join(m.WorkDir, "staged")
	if err := os.RemoveAll(stage); err != nil {
		return err
	}
	if err := copyTree(candidate, stage, false); err != nil {
		return err
	}
	if err := verifyBundle(stage, m.Hooks.PersonalKey); err != nil {
		os.RemoveAll(stage)
		return err
	}
	if m.Hooks.Verify != nil {
		if err := m.Hooks.Verify(stage); err != nil {
			return err
		}
	}
	if err := checkUpgrade(m.InstallDir, stage); err != nil {
		return err
	}
	if m.Hooks.Prepared != nil {
		if err := m.Hooks.Prepared(stage); err != nil {
			return err
		}
	}
	j := journal{Phase: "prepared", HadInstall: exists(m.InstallDir), HadState: exists(m.StateDir)}
	if err := m.save(j); err != nil {
		return err
	}
	if err := call(m.Hooks.Stop); err != nil {
		return m.rollback(j, err)
	}
	if j.HadState {
		partial := filepath.Join(m.WorkDir, "state-backup.partial")
		if err := copyTree(m.StateDir, partial, true); err != nil {
			return m.rollback(j, err)
		}
		if err := durableRename(partial, filepath.Join(m.WorkDir, "state-backup")); err != nil {
			return m.rollback(j, err)
		}
		if err := syncDir(m.WorkDir); err != nil {
			return m.rollback(j, err)
		}
	}
	j.Phase = "backed-up"
	if err := m.save(j); err != nil {
		return m.rollback(j, err)
	}
	if j.HadInstall {
		if err := durableRename(m.InstallDir, filepath.Join(m.WorkDir, "old")); err != nil {
			return m.rollback(j, err)
		}
	}
	j.Phase = "replacing"
	if err := m.save(j); err != nil {
		return m.rollback(j, err)
	}
	if err := durableRename(stage, m.InstallDir); err != nil {
		return m.rollback(j, err)
	}
	if err := syncDir(filepath.Dir(m.InstallDir)); err != nil {
		return m.rollback(j, err)
	}
	if err := syncDir(m.WorkDir); err != nil {
		return m.rollback(j, err)
	}
	j.Phase = "health-check"
	if err := m.save(j); err != nil {
		return m.rollback(j, err)
	}
	if err := call(m.Hooks.Start); err != nil {
		return m.rollback(j, err)
	}
	if err := call(m.Hooks.Health); err != nil {
		return m.rollback(j, err)
	}
	j.Phase = "committed"
	if err := m.save(j); err != nil {
		return m.rollback(j, err)
	}
	return m.cleanup()
}

// Recover rolls back an interrupted transaction before allowing a new one.
func (m *Manager) Recover() error {
	b, err := readRegular(m.journalPath(), 4096)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	j, err := decodeJournal(b)
	if err != nil {
		return err
	}
	if j.Phase == "committed" {
		return m.cleanup()
	}
	return m.rollback(j, nil)
}
func (m *Manager) rollback(j journal, cause error) error {
	if err := call(m.Hooks.Stop); err != nil {
		return fmt.Errorf("%w: %v", ErrRollbackBlocked, err)
	}
	old := filepath.Join(m.WorkDir, "old")
	if exists(old) {
		if err := os.RemoveAll(m.InstallDir); err != nil {
			return err
		}
		if err := durableRename(old, m.InstallDir); err != nil {
			return err
		}
	} else if !j.HadInstall && (j.Phase == "replacing" || j.Phase == "health-check") {
		if err := os.RemoveAll(m.InstallDir); err != nil {
			return err
		}
	}
	backup := filepath.Join(m.WorkDir, "state-backup")
	if exists(backup) {
		restore := m.StateDir + ".restore"
		if err := os.RemoveAll(restore); err != nil {
			return err
		}
		if err := copyTree(backup, restore, true); err != nil {
			return err
		}
		if err := os.RemoveAll(m.StateDir); err != nil {
			return err
		}
		if err := durableRename(restore, m.StateDir); err != nil {
			return err
		}
	} else if !j.HadState && (j.Phase == "health-check" || j.Phase == "replacing") {
		if err := os.RemoveAll(m.StateDir); err != nil {
			return err
		}
	}
	if err := syncDir(filepath.Dir(m.InstallDir)); err != nil {
		return err
	}
	if exists(m.StateDir) {
		if err := syncDir(filepath.Dir(m.StateDir)); err != nil {
			return err
		}
	}
	if j.HadInstall {
		if err := call(m.Hooks.Start); err != nil {
			return fmt.Errorf("rollback service start failed: %w", err)
		}
	}
	if err := m.cleanup(); err != nil {
		return err
	}
	if cause != nil {
		return fmt.Errorf("upgrade rolled back: %w", cause)
	}
	return nil
}
func (m *Manager) journalPath() string { return filepath.Join(m.WorkDir, "journal.json") }
func (m *Manager) save(j journal) error {
	j.Schema = 1
	b, _ := json.Marshal(j)
	p := m.journalPath()
	f, err := os.OpenFile(p+".tmp", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = durableRename(p+".tmp", p); err != nil {
		return err
	}
	return syncDir(m.WorkDir)
}
func (m *Manager) cleanup() error {
	for _, n := range []string{"old", "state-backup", "state-backup.partial", "staged"} {
		if err := os.RemoveAll(filepath.Join(m.WorkDir, n)); err != nil {
			return err
		}
	}
	if err := os.Remove(m.journalPath()); err != nil && !os.IsNotExist(err) {
		return err
	}
	return syncDir(m.WorkDir)
}
func exists(p string) bool { _, e := os.Lstat(p); return e == nil }
func call(f func() error) error {
	if f != nil {
		return f()
	}
	return nil
}
func copyTree(src, dst string, private bool) error {
	var dirs []string
	var total int64
	count := 0
	err := filepath.WalkDir(src, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.Type()&os.ModeSymlink != 0 {
			return errors.New("symlinks forbidden during transaction")
		}
		rel, e := filepath.Rel(src, p)
		if e != nil {
			return e
		}
		out := filepath.Join(dst, rel)
		if d.IsDir() {
			mode := os.FileMode(0755)
			if private {
				mode = 0700
			}
			if e := os.MkdirAll(out, mode); e != nil {
				return e
			}
			dirs = append(dirs, out)
			return nil
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		if !info.Mode().IsRegular() {
			return errors.New("nonregular file in transaction")
		}
		in, e := openRegular(p, 2<<30)
		if e != nil {
			return e
		}
		total += info.Size()
		count++
		if total > 2<<30 || count > 20000 {
			in.Close()
			return errors.New("transaction input size/count limit")
		}
		mode := info.Mode().Perm() & 0755
		if private {
			mode = 0600
		}
		f, e := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if e != nil {
			in.Close()
			return e
		}
		var copied int64
		copied, e = io.Copy(f, io.LimitReader(in, info.Size()+1))
		if e == nil && copied != info.Size() {
			e = errors.New("package file changed during copy")
		}
		in.Close()
		if e == nil {
			e = f.Sync()
		}
		ce := f.Close()
		if e != nil {
			return e
		}
		return ce
	})
	if err != nil {
		return err
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		if err = syncDir(dirs[i]); err != nil {
			return err
		}
	}
	return syncDir(filepath.Dir(dst))
}

// checkUpgrade rejects unsafe downgrades and unknown schema migrations before stopping service.
func checkUpgrade(installed, candidate string) error {
	type meta struct {
		Version string `json:"product_version"`
		Schema  int    `json:"config_schema"`
	}
	read := func(p string) (meta, error) {
		var m meta
		b, e := readRegular(filepath.Join(p, "manifest.json"), 64<<10)
		if e != nil {
			return m, e
		}
		e = json.Unmarshal(b, &m)
		return m, e
	}
	next, e := read(candidate)
	if e != nil {
		return e
	}
	nv, e := version(next.Version)
	if e != nil {
		return e
	}
	if next.Schema != 1 {
		return errors.New("unsupported configuration schema")
	}
	if !exists(installed) {
		return nil
	}
	old, e := read(installed)
	if e != nil {
		return errors.New("cannot validate installed version")
	}
	ov, e := version(old.Version)
	if e != nil {
		return e
	}
	if old.Schema != next.Schema {
		return errors.New("configuration migration has not been accepted")
	}
	for i := 0; i < 3; i++ {
		if nv[i] < ov[i] {
			return errors.New("unsafe product downgrade rejected")
		}
		if nv[i] > ov[i] {
			return nil
		}
	}
	return nil
}
func version(s string) ([3]int, error) {
	var out [3]int
	p := strings.Split(s, ".")
	if len(p) != 3 {
		return out, errors.New("only stable SemVer X.Y.Z bundles are accepted")
	}
	for i, v := range p {
		for _, c := range v {
			if c < '0' || c > '9' {
				return out, errors.New("invalid SemVer")
			}
		}
		if len(v) > 1 && v[0] == '0' {
			return out, errors.New("invalid SemVer")
		}
		n, e := strconv.Atoi(v)
		if e != nil || n < 0 {
			return out, errors.New("invalid SemVer")
		}
		out[i] = n
	}
	return out, nil
}

// VerifySignature authenticates the complete checksum manifest using a compiled publisher key.
// The caller never obtains this key from the bundle, environment, GUI or a command argument.
func VerifySignature(root string, publicKey []byte) error {
	if len(publicKey) != ed25519.PublicKeySize {
		return errors.New("publisher trust key is not configured")
	}
	manifest, e := readRegular(filepath.Join(root, "SHA256SUMS"), 2<<20)
	if e != nil {
		return e
	}
	if len(manifest) > 2<<20 {
		return errors.New("checksum manifest too large")
	}
	sig, e := readRegular(filepath.Join(root, "SHA256SUMS.sig"), 64)
	if e != nil {
		return e
	}
	if len(sig) != ed25519.SignatureSize || !ed25519.Verify(publicKey, manifest, sig) {
		return errors.New("publisher signature rejected")
	}
	return nil
}
func decodeJournal(b []byte) (journal, error) {
	var j journal
	var fields struct {
		Schema  *int    `json:"schema_version"`
		Phase   *string `json:"phase"`
		Install *bool   `json:"had_install"`
		State   *bool   `json:"had_state"`
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if len(b) > 4096 || d.Decode(&fields) != nil || d.Decode(new(any)) != io.EOF || fields.Schema == nil || *fields.Schema != 1 || fields.Phase == nil || fields.Install == nil || fields.State == nil {
		return j, errors.New("corrupt update journal; manual recovery required")
	}
	switch *fields.Phase {
	case "prepared", "backed-up", "replacing", "health-check", "committed":
	default:
		return j, errors.New("unknown update journal phase; manual recovery required")
	}
	return journal{Schema: 1, Phase: *fields.Phase, HadInstall: *fields.Install, HadState: *fields.State}, nil
}

// AllowActiveLaunch permits the service launcher's health-check child while the updater holds
// the exclusive transaction lock. Other phases must wait rather than starting a mixed bundle.
func AllowActiveLaunch(work string) error {
	b, e := readRegular(filepath.Join(work, "journal.json"), 4096)
	if e != nil {
		return e
	}
	j, e := decodeJournal(b)
	if e != nil {
		return e
	}
	if j.Phase != "health-check" {
		return errors.New("update in progress; service launch deferred")
	}
	return nil
}

func readRegular(path string, max int64) ([]byte, error) {
	f, e := openRegular(path, max)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, max+1))
	if e != nil {
		return nil, e
	}
	if int64(len(b)) > max {
		return nil, errors.New("package file grew beyond limit")
	}
	return b, nil
}
