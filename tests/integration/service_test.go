//go:build integration && linux

package integration

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"easytier.desktop/internal/domain"
	"easytier.desktop/internal/ipc"
	"easytier.desktop/internal/protocol"
	"easytier.desktop/internal/service"
	"easytier.desktop/internal/version"
)

const testSecret = "INTEGRATION-SECRET-DO-NOT-EXPORT-7391"

// fixture runs the production service and authenticated IPC with no TUN privileges.
type fixture struct {
	svc      *service.Service
	client   *ipc.Client
	endpoint string
	stateDir string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	binaries := os.Getenv("EASYTIER_TEST_BINARIES")
	if binaries == "" {
		t.Skip("set EASYTIER_TEST_BINARIES to fixed verified Linux bundle")
	}
	base := t.TempDir()
	if err := os.Chmod(base, 0700); err != nil {
		t.Fatal(err)
	}
	svc, err := service.New(service.Options{StateDir: filepath.Join(base, "state"), BinaryDir: binaries, NoTUN: true, Trusted: false})
	if err != nil {
		t.Fatal(err)
	}
	endpoint := filepath.Join(base, "helper.sock")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- ipc.Serve(ctx, ipc.Options{Endpoint: endpoint, AllowedUID: uint32(os.Geteuid()), Handler: svc.Handle})
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
		if err := svc.Close(); err != nil {
			t.Error(err)
		}
	})
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(endpoint); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("IPC readiness timeout")
		}
		time.Sleep(10 * time.Millisecond)
	}
	return &fixture{svc: svc, client: ipc.New(endpoint), endpoint: endpoint, stateDir: filepath.Join(base, "state")}
}
func call(t *testing.T, c *ipc.Client, method string, p any, out any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	if err := c.Call(ctx, method, p, out); err != nil {
		t.Fatalf("%s: %v", method, err)
	}
}
func create(t *testing.T, f *fixture, name string) domain.Profile {
	t.Helper()
	var out struct {
		Profile domain.Profile `json:"profile"`
	}
	call(t, f.client, "SaveProfile", map[string]any{"profile": domain.Profile{Name: name, NetworkName: "isolated-integration", Hostname: "integration-node", Peers: []string{}, Listeners: []string{}}, "secret": testSecret, "expected_revision": 0}, &out)
	if out.Profile.ID == "" || out.Profile.Revision != 1 || !out.Profile.HasSecret {
		t.Fatalf("invalid saved profile metadata: %+v", out.Profile)
	}
	return out.Profile
}
func snapshot(t *testing.T, f *fixture) domain.Snapshot {
	t.Helper()
	var s domain.Snapshot
	call(t, f.client, "Snapshot", map[string]any{}, &s)
	return s
}
func awaitState(t *testing.T, f *fixture, id, want string) domain.NetworkState {
	t.Helper()
	deadline := time.Now().Add(25 * time.Second)
	for {
		s := snapshot(t, f).Networks[id]
		if strings.EqualFold(s.ObservedState, want) {
			return s
		}
		if strings.EqualFold(s.ObservedState, "Failed") {
			t.Fatalf("core failed: %s", s.LastError)
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected %s got %+v", want, s)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// TestRealLifecycle validates actual fixed-release Core readiness and GUI-independent lifetime.
func TestRealLifecycle(t *testing.T) {
	f := newFixture(t)
	p := create(t, f, "Local validation")
	var started map[string]any
	call(t, f.client, "StartNetwork", map[string]any{"profile_id": p.ID, "expected_revision": p.Revision}, &started)
	if started["operation_id"] == nil {
		t.Fatal("start must return operation ID")
	}
	s := awaitState(t, f, p.ID, "Running")
	if s.Node.InstanceID == "" {
		t.Fatal("wrong active profile")
	}
	if s.Node.Hostname != "integration-node" {
		t.Fatalf("actual node identity not read: %+v", s.Node)
	}
	// Each IPC call closes its connection; creating a new client models reopening GUI.
	f.client = ipc.New(f.endpoint)
	time.Sleep(300 * time.Millisecond)
	s = snapshot(t, f).Networks[p.ID]
	if !strings.EqualFold(s.ObservedState, "Running") {
		t.Fatal("disconnect stopped network")
	}
	var diag json.RawMessage
	call(t, f.client, "Diagnostics", map[string]any{}, &diag)
	var all json.RawMessage
	call(t, f.client, "ListProfiles", map[string]any{}, &all)
	stateBytes, _ := json.Marshal(s)
	for name, b := range map[string][]byte{"diagnostics": diag, "profiles": all, "snapshot": stateBytes} {
		if strings.Contains(string(b), testSecret) {
			t.Fatalf("secret leaked in %s", name)
		}
	}
	second := create(t, f, "Second configuration")
	call(t, f.client, "StartNetwork", map[string]any{"profile_id": second.ID, "expected_revision": second.Revision}, nil)
	other := awaitState(t, f, second.ID, "Running")
	if other.Node.InstanceID == s.Node.InstanceID {
		t.Fatal("shared instance identity")
	}
	call(t, f.client, "StopNetwork", map[string]any{"profile_id": second.ID}, nil)
	awaitState(t, f, second.ID, "Stopped")
	if snapshot(t, f).Networks[p.ID].Node.InstanceID != s.Node.InstanceID {
		t.Fatal("unrelated network stopped")
	}
	call(t, f.client, "StopNetwork", map[string]any{"profile_id": p.ID}, nil)
	awaitState(t, f, p.ID, "Stopped")
	time.Sleep(300 * time.Millisecond)
	if !strings.EqualFold(snapshot(t, f).Networks[p.ID].ObservedState, "Stopped") {
		t.Fatal("manual stop restarted")
	}
}

// TestRevisionImportAndProtocol checks policy failures through authenticated IPC.
func TestRevisionImportAndProtocol(t *testing.T) {
	f := newFixture(t)
	p := create(t, f, "Revision control")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := f.client.Call(ctx, "SaveProfile", map[string]any{"profile": p, "secret": "", "expected_revision": 0}, nil)
	if err == nil || !strings.Contains(err.Error(), "CONFLICT") {
		t.Fatalf("stale revision not rejected: %v", err)
	}
	err = f.client.Call(ctx, "ImportPreview", map[string]any{"toml": "rpc_portal = '0.0.0.0:15888'\n[network_identity]\nnetwork_name='x'\nnetwork_secret='x'"}, nil)
	if err == nil {
		t.Fatal("privileged RPC override import accepted")
	}
	r := rawRequest(t, f.endpoint, protocol.Request{Major: 99, ID: "wrong-version", Method: "SaveProfile", Params: json.RawMessage(`{}`)})
	if r.Error == nil || r.Error.Code != "VERSION_MISMATCH" {
		t.Fatalf("incompatible write accepted: %+v", r)
	}
	r = rawRequest(t, f.endpoint, protocol.Request{Major: protocol.Major, ID: "unknown-method", Method: "RunCommand", Params: json.RawMessage(`{}`)})
	if r.Error == nil {
		t.Fatal("unknown execution method accepted")
	}
	// Known request ID retries must not produce duplicate saved profiles.
	payload, _ := json.Marshal(map[string]any{"profile": domain.Profile{Name: "Idempotent", NetworkName: "isolated", Hostname: "test"}, "secret": testSecret, "expected_revision": 0})
	req := protocol.Request{Major: protocol.Major, ID: "stable-save-request", Method: "SaveProfile", Params: payload}
	a, b := rawRequest(t, f.endpoint, req), rawRequest(t, f.endpoint, req)
	ab, _ := json.Marshal(a)
	bb, _ := json.Marshal(b)
	if string(ab) != string(bb) {
		t.Fatalf("duplicate request changed response: %s / %s", ab, bb)
	}
	var list struct {
		Profiles []domain.Profile `json:"profiles"`
	}
	call(t, f.client, "ListProfiles", map[string]any{}, &list)
	if len(list.Profiles) != 2 {
		t.Fatalf("duplicate request created profiles: %d", len(list.Profiles))
	}
}
func rawRequest(t *testing.T, endpoint string, req protocol.Request) protocol.Response {
	t.Helper()
	c, err := net.DialTimeout("unix", endpoint, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	b, _ := json.Marshal(req)
	var h [4]byte
	binary.BigEndian.PutUint32(h[:], uint32(len(b)))
	if _, err = c.Write(append(h[:], b...)); err != nil {
		t.Fatal(err)
	}
	if _, err = io.ReadFull(c, h[:]); err != nil {
		t.Fatal(err)
	}
	n := binary.BigEndian.Uint32(h[:])
	if n > ipc.MaxMessage {
		t.Fatal("oversized response")
	}
	data := make([]byte, n)
	if _, err = io.ReadFull(c, data); err != nil {
		t.Fatal(err)
	}
	var r protocol.Response
	if err = json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

// TestMalformedMessages proves invalid framing cannot poison the service's next request.
func TestMalformedMessages(t *testing.T) {
	f := newFixture(t)
	for name, data := range map[string][]byte{"zero": {0, 0, 0, 0}, "oversized": {0xff, 0xff, 0xff, 0xff}, "invalid-json": {0, 0, 0, 1, '{'}, "unknown-field": append([]byte{0, 0, 0, 14}, []byte(`{"bogus":true}`)...)} {
		t.Run(name, func(t *testing.T) {
			c, err := net.DialTimeout("unix", f.endpoint, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(2 * time.Second))
			if _, err = c.Write(data); err != nil {
				t.Fatal(err)
			}
			var b [1]byte
			if _, err = c.Read(b[:]); err == nil {
				t.Fatal("malformed request received response")
			}
		})
	}
	var hello map[string]any
	call(t, f.client, "Hello", map[string]any{}, &hello)
	if hello["product_version"] != version.Desktop || hello["core_version"] != version.Core {
		t.Fatal("service not responsive")
	}
}

// TestClientDeadline bounds a wedged server without blocking the GUI worker forever.
func TestClientDeadline(t *testing.T) {
	dir := t.TempDir()
	endpoint := filepath.Join(dir, "wedged.sock")
	ln, err := net.Listen("unix", endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	done := make(chan struct{})
	defer close(done)
	go func() {
		conn, e := ln.Accept()
		if e != nil {
			return
		}
		defer conn.Close()
		<-done
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	start := time.Now()
	err = ipc.New(endpoint).Call(ctx, "Hello", map[string]any{}, nil)
	if err == nil {
		t.Fatal("wedged server did not time out")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("deadline overrun: %s", elapsed)
	}
}

// TestCorruptStoreFailsClosed rejects unreadable authority instead of starting defaults.
func TestCorruptStoreFailsClosed(t *testing.T) {
	binaries := os.Getenv("EASYTIER_TEST_BINARIES")
	if binaries == "" {
		t.Skip("set EASYTIER_TEST_BINARIES")
	}
	state := t.TempDir()
	if err := os.Chmod(state, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "profiles.json"), []byte(`{"schema":1,"profiles":`), 0600); err != nil {
		t.Fatal(err)
	}
	svc, err := service.New(service.Options{StateDir: state, BinaryDir: binaries, NoTUN: true, Trusted: false})
	if err == nil {
		svc.Close()
		t.Fatal("corrupt config silently accepted")
	}
}

// TestHelperCrashReapsCore checks the actual Linux parent-death cleanup contract.
func TestHelperCrashReapsCore(t *testing.T) {
	harness, binaries := os.Getenv("EASYTIER_TEST_HARNESS"), os.Getenv("EASYTIER_TEST_BINARIES")
	if harness == "" || binaries == "" {
		t.Skip("set EASYTIER_TEST_HARNESS and EASYTIER_TEST_BINARIES")
	}
	base := t.TempDir()
	if err := os.Chmod(base, 0700); err != nil {
		t.Fatal(err)
	}
	endpoint := filepath.Join(base, "crash.sock")
	state := filepath.Join(base, "state")
	cmd := exec.Command(harness, "-state", state, "-socket", endpoint, "-binaries", binaries)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	t.Cleanup(func() {
		if !waited {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	f := &fixture{client: ipc.New(endpoint), endpoint: endpoint, stateDir: filepath.Join(base, "state")}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(endpoint); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("harness readiness timeout")
		}
		time.Sleep(20 * time.Millisecond)
	}
	p := create(t, f, "Crash recovery")
	call(t, f.client, "StartNetwork", map[string]any{"profile_id": p.ID, "expected_revision": p.Revision}, nil)
	awaitState(t, f, p.ID, "Running")
	// Enumerate only direct children of the known Helper's threads, then require
	// both the fixed Core path and this test's private state path in command line.
	children := []int{}
	tasks, err := filepath.Glob(filepath.Join("/proc", strconv.Itoa(cmd.Process.Pid), "task", "*", "children"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range tasks {
		b, _ := os.ReadFile(path)
		for _, token := range strings.Fields(string(b)) {
			pid, e := strconv.Atoi(token)
			if e != nil {
				continue
			}
			args, _ := os.ReadFile(filepath.Join("/proc", token, "cmdline"))
			if strings.Contains(string(args), filepath.Join(binaries, "easytier-core")) && strings.Contains(string(args), state) {
				children = append(children, pid)
			}
		}
	}
	// Some procfs mounts omit per-thread children files. Discover by the
	// unpredictable test-owned config path, then verify the recorded parent PID.
	if len(children) == 0 {
		paths, _ := filepath.Glob("/proc/[0-9]*/cmdline")
		for _, path := range paths {
			args, e := os.ReadFile(path)
			if e != nil {
				continue
			}
			if !strings.Contains(string(args), filepath.Join(binaries, "easytier-core")) || !strings.Contains(string(args), state) {
				continue
			}
			pid, e := strconv.Atoi(filepath.Base(filepath.Dir(path)))
			if e != nil {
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
			if len(fields) < 2 || fields[1] != strconv.Itoa(cmd.Process.Pid) {
				continue
			}
			children = append(children, pid)
		}
		t.Logf("procfs child discovery fallback: helper=%d, children files=%d, confirmed Core children=%d", cmd.Process.Pid, len(tasks), len(children))
	}
	t.Cleanup(func() {
		for _, pid := range children {
			args, _ := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cmdline"))
			if strings.Contains(string(args), filepath.Join(binaries, "easytier-core")) && strings.Contains(string(args), state) {
				if child, e := os.FindProcess(pid); e == nil {
					_ = child.Kill()
				}
			}
		}
	})
	if len(children) != 1 {
		t.Fatalf("expected exactly one owned Core child, got %d", len(children))
	}
	if err = cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	waited = true
	deadline = time.Now().Add(5 * time.Second)
	for {
		live := false
		for _, pid := range children {
			b, e := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
			if e == nil {
				end := strings.LastIndexByte(string(b), ')')
				if end >= 0 && len(b) > end+2 && b[end+2] != 'Z' {
					live = true
				}
			}
		}
		if !live {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Core survived Helper SIGKILL")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// A real service supervisor recreates its endpoint after a crash. The test
	// removes only its own stale socket after confirming the old Helper exited.
	if err := os.Remove(endpoint); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	restarted := exec.Command(harness, "-state", state, "-socket", endpoint, "-binaries", binaries)
	if err := restarted.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restarted.Process.Kill(); _ = restarted.Wait() })
	deadline = time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(endpoint); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("restarted harness readiness timeout")
		}
		time.Sleep(20 * time.Millisecond)
	}
	f.client = ipc.New(endpoint)
	restored := awaitState(t, f, p.ID, "Running")
	if restored.Node.InstanceID == "" {
		t.Fatal("same-boot desired instance not restored")
	}
	call(t, f.client, "StopNetwork", map[string]any{"profile_id": p.ID}, nil)
	awaitState(t, f, p.ID, "Stopped")

}
