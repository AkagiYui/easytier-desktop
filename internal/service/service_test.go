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
	return protocol.Request{Major: 1, ID: id, Method: method, Params: b}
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
	r.Major = 2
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
	id := s.begin("StartNetwork")
	_ = s.Close()
	s, e = New(opts)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if s.Snapshot().OperationID != id {
		t.Fatal("restored operation undiscoverable")
	}
	result := s.Handle(context.Background(), request("read-restored", "GetOperation", map[string]any{"operation_id": id}))
	op := result.Result.(domain.Operation)
	if op.Status != "Interrupted" || op.FinishedAt == "" {
		t.Fatal(op)
	}
}
