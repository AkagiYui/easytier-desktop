//go:build integration && linux

package integration

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"easytier.desktop/internal/configstore"
	"easytier.desktop/internal/diagnostics"
	"easytier.desktop/internal/domain"
	"easytier.desktop/internal/service"
	"easytier.desktop/internal/update"
)

// TestStopAfterDesiredWriteFailure never lets storage failure make disconnect impossible.
func TestStopAfterDesiredWriteFailure(t *testing.T) {
	f := newFixture(t)
	p := create(t, f, "Stop failure injection")
	call(t, f.client, "StartNetwork", map[string]any{"profile_id": p.ID, "expected_revision": p.Revision}, nil)
	awaitState(t, f, p.ID, "Running")
	owned := findOwnedCore(t, f.stateDir)
	if len(owned) != 1 {
		t.Fatalf("expected one verified Core before fault, got %d", len(owned))
	}
	path := filepath.Join(f.stateDir, "desired.json")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = f.client.Call(ctx, "StopNetwork", map[string]any{"profile_id": p.ID}, nil)
	_ = f.client.Call(ctx, "StopNetwork", map[string]any{"profile_id": p.ID}, nil)
	// Storage remains broken here: disconnect must still terminate the actual Core.
	deadline := time.Now().Add(10 * time.Second)
	for {
		live := false
		for _, pid := range owned {
			b, e := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
			if e == nil {
				end := strings.LastIndexByte(string(b), ')')
				if end >= 0 && len(b) > end+2 && b[end+2] != 'Z' {
					live = true
				}
			}
		}
		snap := snapshot(t, f).Networks[p.ID]
		if !live && snap.ObservedState != "Running" && snap.ObservedState != "Starting" && snap.ObservedState != "Stopping" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("storage failure prevented disconnect: live=%v state=%s", live, snap.ObservedState)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		t.Fatal("fault was removed before kernel process termination proof")
	}
	// Recover the failed backing-store object, then verify subsequent stop is safe.
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	call(t, f.client, "StopNetwork", map[string]any{"profile_id": p.ID}, nil)
	awaitState(t, f, p.ID, "Stopped")
	if got := snapshot(t, f).Networks[p.ID].DesiredState; got != "Stopped" {
		t.Fatalf("manual stop intent lost: %s", got)
	}
}

// TestStopDuringRestart verifies that transitional Stopped never consumes stop intent.
func TestStopDuringRestart(t *testing.T) {
	f := newFixture(t)
	p := create(t, f, "Restart cancellation")
	call(t, f.client, "StartNetwork", map[string]any{"profile_id": p.ID, "expected_revision": p.Revision}, nil)
	awaitState(t, f, p.ID, "Running")
	for i := 0; i < 5; i++ {
		call(t, f.client, "RestartNetwork", map[string]any{"profile_id": p.ID, "expected_revision": p.Revision}, nil)
		// Issue stop while restart is in flight, including the stop/start transition.
		time.Sleep(time.Duration(i*10) * time.Millisecond)
		call(t, f.client, "StopNetwork", map[string]any{"profile_id": p.ID}, nil)
		awaitState(t, f, p.ID, "Stopped")
		time.Sleep(150 * time.Millisecond)
		s := snapshot(t, f).Networks[p.ID]
		if s.DesiredState != "Stopped" || s.ObservedState != "Stopped" {
			t.Fatalf("restart overrode manual stop: %+v", s)
		}
		if i < 4 {
			call(t, f.client, "StartNetwork", map[string]any{"profile_id": p.ID, "expected_revision": p.Revision}, nil)
			awaitState(t, f, p.ID, "Running")
		}
	}
}

// TestGenerationAncestorSymlinkRejected forbids loading secrets through a redirected ancestor.
func TestGenerationAncestorSymlinkRejected(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "state")
	st, err := configstore.New(state)
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.Save(domain.Profile{Name: "stored", NetworkName: "local"}, "test-secret", 0)
	if err != nil {
		t.Fatal(err)
	}
	external := filepath.Join(root, "elsewhere")
	if err = os.Rename(filepath.Join(state, "generations"), external); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(external, filepath.Join(state, "generations")); err != nil {
		t.Fatal(err)
	}
	if _, err = configstore.New(state); err == nil {
		t.Fatal("secret store accepted symlinked generations ancestor")
	}
}

// TestIncompleteRecoveryJournalFailsClosed proves corrupt metadata cannot authorize deletion.
func TestIncompleteRecoveryJournalFailsClosed(t *testing.T) {
	for name, body := range map[string]string{"missing-booleans": `{"schema_version":1,"phase":"replacing"}`, "unknown-phase": `{"schema_version":1,"phase":"invented","had_install":false,"had_state":false}`, "unknown-field": `{"schema_version":1,"phase":"replacing","had_install":false,"had_state":false,"extra":true}`} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			installed, state, work := filepath.Join(root, "installed"), filepath.Join(root, "state"), filepath.Join(root, "work")
			for _, dir := range []string{installed, state, work} {
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "sentinel"), []byte("owned-data"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(work, "journal.json"), []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			calls := 0
			m := update.Manager{InstallDir: installed, StateDir: state, WorkDir: work, Hooks: update.Hooks{Stop: func() error { calls++; return nil }}}
			if err := m.Recover(); err == nil {
				t.Error("corrupt/incomplete update journal accepted")
			}
			if calls != 0 {
				t.Error("invalid journal reached service stop")
			}
			for _, dir := range []string{installed, state} {
				if _, err := os.Stat(filepath.Join(dir, "sentinel")); err != nil {
					t.Errorf("invalid journal destroyed existing data: %s", filepath.Base(dir))
				}
			}
		})
	}
}

// TestSensitiveLogJSONEscaping covers JSON's HTML escapes in a secret, not only raw bytes.
func TestSensitiveLogJSONEscaping(t *testing.T) {
	secret := "audit-<private>&-7391"
	encoded, _ := json.Marshal(secret)
	var lines []string
	w := diagnostics.NewWriter(secret, func(line string) { lines = append(lines, line) })
	if _, err := w.Write([]byte("credential rejected: " + string(encoded) + "\n")); err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 {
		t.Fatal("missing sanitized log")
	}
	if strings.Contains(lines[0], secret) || strings.Contains(lines[0], string(encoded)) {
		t.Fatal("JSON-escaped current secret leaked into product log")
	}
}

// findOwnedCore uses exact binary, unpredictable fixture directory and parent identity.
func findOwnedCore(t *testing.T, state string) []int {
	t.Helper()
	var pids []int
	binary := filepath.Join(os.Getenv("EASYTIER_TEST_BINARIES"), "easytier-core")
	paths, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	for _, path := range paths {
		args, e := os.ReadFile(path)
		if e != nil || !strings.Contains(string(args), binary) || !strings.Contains(string(args), state) {
			continue
		}
		stat, e := os.ReadFile(filepath.Join(filepath.Dir(path), "stat"))
		if e != nil {
			continue
		}
		end := strings.LastIndexByte(string(stat), ')')
		if end < 0 {
			continue
		}
		fields := strings.Fields(string(stat)[end+1:])
		if len(fields) < 2 || fields[1] != strconv.Itoa(os.Getpid()) {
			continue
		}
		pid, e := strconv.Atoi(filepath.Base(filepath.Dir(path)))
		if e == nil {
			pids = append(pids, pid)
		}
	}
	return pids
}

// TestOversizedReplayLedgerFailsClosed forbids silently forgetting mutation history.
func TestOversizedReplayLedgerFailsClosed(t *testing.T) {
	state := t.TempDir()
	if err := os.Chmod(state, 0700); err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat(" ", 2<<20) + "{}"
	if err := os.WriteFile(filepath.Join(state, "requests.json"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	svc, err := service.New(service.Options{StateDir: state, BinaryDir: filepath.Join(state, "missing-binaries"), NoTUN: true, Trusted: false})
	if err == nil {
		svc.Close()
		t.Fatal("oversized mutation ledger silently ignored; retry history lost")
	}
}

// TestHostileConfigInputsCannotReachFilesOrCommands exercises the exposed IPC boundary.
func TestHostileConfigInputsCannotReachFilesOrCommands(t *testing.T) {
	f := newFixture(t)
	p := create(t, f, "Boundary check")
	sentinel := filepath.Join(filepath.Dir(f.stateDir), "outside-sentinel")
	original := []byte("must remain untouched")
	if err := os.WriteFile(sentinel, original, 0600); err != nil {
		t.Fatal(err)
	}
	attacks := []struct {
		name, method string
		params       any
	}{
		{"path-as-profile", "DeleteProfile", map[string]any{"profile_id": "../outside-sentinel", "expected_revision": 1}},
		{"absolute-profile", "StartNetwork", map[string]any{"profile_id": sentinel, "expected_revision": 1}},
		{"arbitrary-binary", "StartNetwork", map[string]any{"profile_id": p.ID, "expected_revision": p.Revision, "binary_path": sentinel}},
		{"arbitrary-args", "StartNetwork", map[string]any{"profile_id": p.ID, "expected_revision": p.Revision, "args": []string{"--rpc-portal", "0.0.0.0:19000"}}},
		{"log-path-import", "ImportPreview", map[string]any{"toml": "[file_logger]\ndir=" + strconv.Quote(filepath.Dir(sentinel)) + "\n[network_identity]\nnetwork_name='x'\nnetwork_secret='x'"}},
		{"listener-override", "ImportPreview", map[string]any{"toml": "rpc_portal='0.0.0.0:19000'\n[network_identity]\nnetwork_name='x'\nnetwork_secret='x'"}},
		{"export-secret", "ExportSecrets", map[string]any{"profile_id": p.ID}},
		{"execute-command", "RunCommand", map[string]any{"command": sentinel, "uid": 0}},
	}
	for _, a := range attacks {
		t.Run(a.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if err := f.client.Call(ctx, a.method, a.params, nil); err == nil {
				t.Fatal("hostile input accepted")
			}
		})
	}
	got, err := os.ReadFile(sentinel)
	if err != nil || string(got) != string(original) {
		t.Fatal("hostile API input modified outside file")
	}
	s := snapshot(t, f)
	if len(s.Networks) != 0 {
		t.Fatal("hostile request started a Core")
	}
}

// TestBundleMetadataRejectsFIFO rejects hostile package objects without blocking an installer.
func TestBundleMetadataRejectsFIFO(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "manifest.json")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- update.VerifyBundle(root) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("FIFO package metadata accepted")
		}
	case <-time.After(300 * time.Millisecond):
		// Release only this test's FIFO so no blocked test goroutine remains.
		f, err := os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0600)
		if err == nil {
			_, _ = f.Write([]byte("{}"))
			_ = f.Close()
		}
		select {
		case <-done:
		case <-time.After(time.Second):
		}
		t.Fatal("package verification blocked reading untrusted FIFO metadata")
	}
}

// TestBundleAuthenticationNegotiation ties Hello to the exact tested bundle manifest.
func TestBundleAuthenticationNegotiation(t *testing.T) {
	f := newFixture(t)
	data, err := os.ReadFile(filepath.Join(os.Getenv("EASYTIER_TEST_BINARIES"), "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		EasyTier struct {
			Protocol string `json:"rpc_auth_protocol"`
			Patch    string `json:"patch_revision"`
		} `json:"easytier"`
	}
	if err = json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	var h struct {
		Authenticated bool `json:"rpc_authenticated"`
		Available     bool `json:"core_available"`
	}
	call(t, f.client, "Hello", map[string]any{}, &h)
	if !h.Available {
		t.Fatal("tested Core/CLI bundle is unavailable")
	}
	expected := m.EasyTier.Protocol == "stdin-v1" && m.EasyTier.Patch == "rpc-auth-v1"
	if h.Authenticated != expected {
		t.Fatalf("Hello authentication mismatch: bundle=%v helper=%v", expected, h.Authenticated)
	}
	if expected {
		t.Log("authenticated bundle selected; real lifecycle tests must use the authenticated Core/CLI pair")
	} else {
		t.Log("official unpatched control bundle selected; no authentication claim")
	}
}
