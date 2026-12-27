package service

import (
	"context"
	"easytier.desktop/internal/domain"
	"easytier.desktop/internal/protocol"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testService(t *testing.T) *Service {
	t.Helper()
	dir := t.TempDir()
	_ = os.Chmod(dir, 0700)
	s, e := New(Options{StateDir: dir, BinaryDir: filepath.Join(dir, "missing"), NoTUN: true})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}
func request(id, method string, p any) protocol.Request {
	b, _ := json.Marshal(p)
	return protocol.Request{Major: protocol.Major, ID: id, Method: method, Params: b}
}
func TestAPISecretsConflictAndReplay(t *testing.T) {
	s := testService(t)
	r := request("save-one", "SaveProfile", map[string]any{"profile": domain.Profile{Name: "local", NetworkName: "test", Hostname: "node"}, "secret": "PRIVATE_SENTINEL", "expected_revision": 0})
	res := s.Handle(context.Background(), r)
	if res.Error != nil {
		t.Fatal(res.Error)
	}
	b, _ := json.Marshal(res)
	if strings.Contains(string(b), "PRIVATE_SENTINEL") {
		t.Fatal("secret leaked")
	}
	again := s.Handle(context.Background(), r)
	same, _ := json.Marshal(again)
	if string(b) != string(same) || len(s.store.List()) != 1 {
		t.Fatal("replay duplicated mutation")
	}
	r.Params = []byte(`{}`)
	if s.Handle(context.Background(), r).Error.Code != "IDEMPOTENCY_CONFLICT" {
		t.Fatal("reused ID allowed")
	}
	diag, _ := json.Marshal(s.Handle(context.Background(), request("diag", "Diagnostics", map[string]any{})))
	if strings.Contains(string(diag), "PRIVATE_SENTINEL") {
		t.Fatal("diagnostics leak")
	}
}
func TestProtocolAndUnknownFields(t *testing.T) {
	s := testService(t)
	r := request("wrong", "Hello", map[string]any{})
	r.Major = 1
	if got := s.Handle(context.Background(), r); got.Error.Code != "VERSION_MISMATCH" {
		t.Fatal(got)
	}
	r = request("unknown", "StopNetwork", map[string]any{"command": "shell"})
	if got := s.Handle(context.Background(), r); got.Error.Code != "INVALID_REQUEST" {
		t.Fatal(got)
	}
}
func TestProductionStartFailsClosed(t *testing.T) {
	s := testService(t)
	p, e := s.store.Save(domain.Profile{Name: "local", NetworkName: "test", Hostname: "node"}, "private", 0)
	if e != nil {
		t.Fatal(e)
	}
	s.opts.Trusted = true
	r := request("start", "StartNetwork", map[string]any{"profile_id": p.ID, "expected_revision": p.Revision})
	got := s.Handle(context.Background(), r)
	if got.Error == nil || got.Error.Code != "SECURITY_BLOCKED" {
		t.Fatal(got)
	}
}
func TestIdempotencyPersistsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	_ = os.Chmod(dir, 0700)
	opts := Options{StateDir: dir, BinaryDir: filepath.Join(dir, "missing"), NoTUN: true}
	s, e := New(opts)
	if e != nil {
		t.Fatal(e)
	}
	r := request("persisted-save", "SaveProfile", map[string]any{"profile": domain.Profile{Name: "local", NetworkName: "test"}, "secret": "secret"})
	a := s.Handle(context.Background(), r)
	_ = s.Close()
	s, e = New(opts)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	b := s.Handle(context.Background(), r)
	aa, _ := json.Marshal(a)
	bb, _ := json.Marshal(b)
	if string(aa) != string(bb) || len(s.store.List()) != 1 {
		t.Fatal("persistent replay changed mutation")
	}
}

func TestRestoredOperationRemainsDiscoverable(t *testing.T) {
	dir := t.TempDir()
	_ = os.Chmod(dir, 0700)
	opts := Options{StateDir: dir, BinaryDir: filepath.Join(dir, "missing"), NoTUN: true}
	s, e := New(opts)
	if e != nil {
		t.Fatal(e)
	}
	p, e := s.store.Save(domain.Profile{Name: "test", NetworkName: "test"}, "sample", 0)
	if e != nil {
		t.Fatal(e)
	}
	s.mu.Lock()
	id := s.beginLocked("StartNetwork", p.ID)
	s.mu.Unlock()
	_ = s.Close()
	s, e = New(opts)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if s.Snapshot().Operations[p.ID].ID != id {
		t.Fatal("restored operation undiscoverable")
	}
	result := s.Handle(context.Background(), request("read-restored", "GetOperation", map[string]any{"operation_id": id}))
	op := result.Result.(domain.Operation)
	if op.Status != "Interrupted" || op.FinishedAt == "" {
		t.Fatal(op)
	}
}

func TestExportTOMLOnlyPairedHelper(t *testing.T) {
	s := testService(t)
	p, err := s.store.Save(domain.Profile{Name: "lab", NetworkName: "example", DHCP: true}, "export-sentinel", 0)
	if err != nil {
		t.Fatal(err)
	}
	params := map[string]any{"profile_id": p.ID, "expected_revision": p.Revision, "include_secrets": true}
	export := func() protocol.Response {
		return s.Handle(context.Background(), request("export", "ExportTOML", params))
	}
	if export().Error == nil {
		t.Fatal("shared service exposed secrets")
	}
	s.opts.Profiles = s.store
	if export().Error == nil {
		t.Fatal("untrusted helper exposed secrets")
	}
	s.opts.Trusted = true
	params["include_secrets"] = false
	if export().Error == nil {
		t.Fatal("missing explicit consent")
	}
	params["include_secrets"] = true
	params["path"] = "test.toml"
	if export().Error == nil {
		t.Fatal("accepted filesystem path")
	}
	delete(params, "path")
	res := export()
	if res.Error != nil {
		t.Fatal(res.Error)
	}
	if !strings.Contains(string(res.Result.(map[string][]byte)["toml"]), "export-sentinel") {
		t.Fatal("missing backup secret")
	}
	if _, exists := s.requests["export"]; exists {
		t.Fatal("sensitive response cached")
	}
	if _, err = s.store.Save(p, "", p.Revision); err != nil {
		t.Fatal(err)
	}
	if stale := export(); stale.Error == nil || stale.Error.Code != "CONFLICT" {
		t.Fatal("stale revision exported")
	}
}

// The import preview and reviewed save carry JSON framing in addition to TOML.
func TestImportExportNearDocumentLimit(t *testing.T) {
	s := testService(t)
	s.opts.Profiles = s.store
	s.opts.Trusted = true
	text := "dhcp = true\n[network_identity]\nnetwork_name = 'test-network'\nnetwork_secret = 'example'\n#" + strings.Repeat("x", 65444)
	preview := request("preview", "ImportPreview", map[string]any{"toml": text})
	if len(text) > 64<<10 || len(preview.Params) <= 64<<10 {
		t.Fatal("invalid fixture size")
	}
	got := s.Handle(context.Background(), preview)
	if got.Error != nil {
		t.Fatal(got.Error)
	}
	p := got.Result.(map[string]any)["profile"].(domain.Profile)
	saved := s.Handle(context.Background(), request("save", "SaveProfile", map[string]any{"profile": p, "import_toml": text}))
	if saved.Error != nil {
		t.Fatal(saved.Error)
	}
	p = s.store.List()[0]
	resp := s.Handle(context.Background(), request("backup", "ExportTOML", map[string]any{"profile_id": p.ID, "expected_revision": p.Revision, "include_secrets": true}))
	if resp.Error != nil {
		t.Fatal(resp.Error)
	}
	data := resp.Result.(map[string][]byte)["toml"]
	reimport := s.Handle(context.Background(), request("import", "ImportPreview", map[string]any{"toml": string(data)}))
	if reimport.Error != nil {
		t.Fatal(reimport.Error)
	}
	if r := s.Handle(context.Background(), request("oversize", "ImportPreview", map[string]any{"toml": text + strings.Repeat("x", 128)})); r.Error == nil {
		t.Fatal("oversized document accepted")
	}
}
