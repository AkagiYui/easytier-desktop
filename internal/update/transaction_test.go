package update

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	product "easytier.desktop/internal/version"
)

func bundle(t *testing.T, root, version string, ready bool) {
	t.Helper()
	os.MkdirAll(filepath.Join(root, "bin"), 0755)
	for _, n := range []string{"easytier-installer", "easytier-helper", "easytier-core", "easytier-cli", "easytier-desktop", "easytier-healthcheck"} {
		os.WriteFile(filepath.Join(root, "bin", n), []byte(version+"-"+n), 0755)
	}
	os.WriteFile(filepath.Join(root, "manifest.json"), []byte(fmt.Sprintf(`{"product_version":%q,"config_schema":1,"release_ready":%v}`, version, ready)), 0644)
	b, _ := os.ReadFile(filepath.Join(root, "manifest.json"))
	os.WriteFile(filepath.Join(root, "bin/manifest.json"), b, 0644)
	checksums(t, root)
}
func checksums(t *testing.T, root string) {
	t.Helper()
	var lines []string
	filepath.WalkDir(root, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() || d.Name() == "SHA256SUMS" {
			return nil
		}
		b, e := os.ReadFile(p)
		if e != nil {
			return e
		}
		rel, _ := filepath.Rel(root, p)
		lines = append(lines, fmt.Sprintf("%x  %s", sha256.Sum256(b), filepath.ToSlash(rel)))
		return nil
	})
	os.WriteFile(filepath.Join(root, "SHA256SUMS"), []byte(strings.Join(lines, "\n")+"\n"), 0644)
}
func TestBundleGateAndIntegrity(t *testing.T) {
	root := filepath.Join(t.TempDir(), "bundle")
	bundle(t, root, "0.1.0", false)
	if VerifyBundle(root) == nil {
		t.Fatal("release blocker bypassed")
	}
	bundle(t, root, "0.1.0", true)
	if e := VerifyBundle(root); e != nil {
		t.Fatal(e)
	}
	os.WriteFile(filepath.Join(root, "bin/easytier-cli"), []byte("tampered"), 0755)
	if VerifyBundle(root) == nil {
		t.Fatal("tamper accepted")
	}
}
func TestApplyRollbackRestoresWholeCombination(t *testing.T) {
	dir := t.TempDir()
	live := filepath.Join(dir, "live")
	next := filepath.Join(dir, "next")
	state := filepath.Join(dir, "state")
	bundle(t, live, "0.1.0", true)
	bundle(t, next, "0.2.0", true)
	os.Mkdir(state, 0700)
	os.WriteFile(filepath.Join(state, "secret"), []byte("old-config"), 0600)
	m := Manager{live, state, filepath.Join(dir, "work"), Hooks{Health: func() error {
		os.WriteFile(filepath.Join(state, "secret"), []byte("migrated"), 0600)
		return errors.New("injected health failure")
	}}}
	if e := m.Apply(next); e == nil {
		t.Fatal("health failure ignored")
	}
	b, _ := os.ReadFile(filepath.Join(state, "secret"))
	if string(b) != "old-config" {
		t.Fatal("state not restored")
	}
	b, _ = os.ReadFile(filepath.Join(live, "bin/easytier-core"))
	if !strings.HasPrefix(string(b), "0.1.0-") {
		t.Fatal("core not restored")
	}
	if exists(m.journalPath()) {
		t.Fatal("rollback journal not resolved")
	}
}
func TestApplyCommitAndDowngrade(t *testing.T) {
	dir := t.TempDir()
	live := filepath.Join(dir, "live")
	next := filepath.Join(dir, "next")
	bundle(t, live, "0.1.0", true)
	bundle(t, next, "0.2.0", true)
	m := Manager{live, filepath.Join(dir, "state"), filepath.Join(dir, "work"), Hooks{}}
	if e := m.Apply(next); e != nil {
		t.Fatal(e)
	}
	bundle(t, next, "0.1.0", true)
	if e := m.Apply(next); e == nil {
		t.Fatal("downgrade accepted")
	}
}
func TestPartialBackupFailureNeverDestroysState(t *testing.T) {
	dir := t.TempDir()
	live := filepath.Join(dir, "live")
	next := filepath.Join(dir, "next")
	state := filepath.Join(dir, "state")
	bundle(t, live, "0.1.0", true)
	bundle(t, next, "0.2.0", true)
	os.Mkdir(state, 0700)
	os.WriteFile(filepath.Join(state, "a-secret"), []byte("preserve"), 0600)
	os.Symlink("/nonexistent", filepath.Join(state, "z-invalid"))
	m := Manager{live, state, filepath.Join(dir, "work"), Hooks{}}
	if e := m.Apply(next); e == nil {
		t.Fatal("backup failure ignored")
	}
	b, e := os.ReadFile(filepath.Join(state, "a-secret"))
	if e != nil || string(b) != "preserve" {
		t.Fatal("partial backup destroyed original state")
	}
	if _, e = os.Lstat(filepath.Join(state, "z-invalid")); e != nil {
		t.Fatal("original state replaced by partial copy")
	}
}
func TestRecoverInterruptedReplacement(t *testing.T) {
	dir := t.TempDir()
	live := filepath.Join(dir, "live")
	work := filepath.Join(dir, "work")
	os.Mkdir(work, 0700)
	bundle(t, filepath.Join(work, "old"), "0.1.0", true)
	bundle(t, live, "0.2.0", true)
	m := Manager{live, filepath.Join(dir, "state"), work, Hooks{}}
	if e := m.save(journal{Phase: "health-check", HadInstall: true}); e != nil {
		t.Fatal(e)
	}
	if e := m.Recover(); e != nil {
		t.Fatal(e)
	}
	b, _ := os.ReadFile(filepath.Join(live, "bin/easytier-core"))
	if !strings.HasPrefix(string(b), "0.1.0-") {
		t.Fatal("interrupted upgrade not recovered")
	}
}

func TestFailedStopRetainsJournalAndNeverRestoresLiveFiles(t *testing.T) {
	dir := t.TempDir()
	live := filepath.Join(dir, "live")
	next := filepath.Join(dir, "next")
	bundle(t, live, "0.1.0", true)
	bundle(t, next, "0.2.0", true)
	m := Manager{live, filepath.Join(dir, "state"), filepath.Join(dir, "work"), Hooks{Stop: func() error { return errors.New("service will not stop") }}}
	if e := m.Apply(next); !errors.Is(e, ErrRollbackBlocked) {
		t.Fatalf("expected blocked rollback: %v", e)
	}
	if !exists(m.journalPath()) {
		t.Fatal("failed-stop journal discarded")
	}
	b, _ := os.ReadFile(filepath.Join(live, "bin/easytier-core"))
	if !strings.HasPrefix(string(b), "0.1.0-") {
		t.Fatal("mutated live binary after failed stop")
	}
}

func TestDesktopUpgrade(t *testing.T) {
	dir := t.TempDir()
	old, current := filepath.Join(dir, "old"), filepath.Join(dir, "current")
	bundle(t, old, "0.1.0", true)
	bundle(t, current, product.Desktop, true)
	if err := checkUpgrade(old, current); err != nil {
		t.Fatal(err)
	}
	if err := checkUpgrade(current, old); err == nil {
		t.Fatal("previous desktop version was accepted as an upgrade")
	}
}

func TestVersionCanonicalAndSchemaGate(t *testing.T) {
	for _, v := range []string{"+1.2.3", "1.02.3", "1.2.3-rc1", "1.2", "1.2.3.4", "-1.2.3"} {
		if _, e := version(v); e == nil {
			t.Fatalf("noncanonical version %q accepted", v)
		}
	}
	dir := t.TempDir()
	live := filepath.Join(dir, "live")
	next := filepath.Join(dir, "next")
	bundle(t, live, "0.1.0", true)
	bundle(t, next, "0.2.0", true)
	p := filepath.Join(next, "manifest.json")
	b, _ := os.ReadFile(p)
	b = []byte(strings.Replace(string(b), `"config_schema":1`, `"config_schema":2`, 1))
	os.WriteFile(p, b, 0644)
	checksums(t, next)
	m := Manager{live, filepath.Join(dir, "state"), filepath.Join(dir, "work"), Hooks{Stop: func() error { t.Fatal("stopped service before schema check"); return nil }}}
	if e := m.Apply(next); e == nil {
		t.Fatal("unknown schema accepted")
	}
}

func TestJournalRejectsIncompleteUnknownAndTrailingBeforeEffects(t *testing.T) {
	for _, b := range []string{`{"phase":"replacing"}`, `{"schema_version":1,"phase":"replacing","had_install":false}`, `{"schema_version":1,"phase":"unexpected","had_install":false,"had_state":false}`, `{"schema_version":1,"phase":"replacing","had_install":false,"had_state":false,"unknown":1}`, `{"schema_version":1,"phase":"prepared","had_install":false,"had_state":false} {}`, `{"schema_version":1,"phase":"prepared","had_install":"false","had_state":false}`} {
		if _, e := decodeJournal([]byte(b)); e == nil {
			t.Fatalf("accepted corrupt journal %s", b)
		}
	}
}
func TestActiveLaunchRequiresHealthPhase(t *testing.T) {
	d := t.TempDir()
	m := Manager{WorkDir: d}
	for _, phase := range []string{"prepared", "backed-up", "replacing", "committed"} {
		if e := m.save(journal{Phase: phase}); e != nil {
			t.Fatal(e)
		}
		if AllowActiveLaunch(d) == nil {
			t.Fatalf("launched during %s", phase)
		}
	}
	m.save(journal{Phase: "health-check"})
	if e := AllowActiveLaunch(d); e != nil {
		t.Fatal(e)
	}
}

func TestStagedTrustFailurePrecedesInstallationEffects(t *testing.T) {
	dir := t.TempDir()
	next := filepath.Join(dir, "next")
	bundle(t, next, "0.1.0", true)
	called := false
	m := Manager{InstallDir: filepath.Join(dir, "live"), StateDir: filepath.Join(dir, "state"), WorkDir: filepath.Join(dir, "work"), Hooks: Hooks{Verify: func(stage string) error {
		if stage == next {
			t.Fatal("verified mutable source instead of private stage")
		}
		return errors.New("invalid publisher")
	}, Prepared: func(string) error { called = true; return nil }, Stop: func() error { called = true; return nil }}}
	if m.Apply(next) == nil {
		t.Fatal("invalid staged trust accepted")
	}
	if called {
		t.Fatal("performed privileged effects before verification")
	}
	if exists(m.journalPath()) {
		t.Fatal("started transaction for untrusted stage")
	}
}
