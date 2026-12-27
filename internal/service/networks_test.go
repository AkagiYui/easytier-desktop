package service

import (
	"context"
	"os"
	"testing"
	"time"

	"easytier.desktop/internal/configstore"
	"easytier.desktop/internal/domain"
)

func TestResourceConflict(t *testing.T) {
	a := domain.Profile{IPv4: "10.5.1.1", Listeners: []string{"quic://0.0.0.0:5511", "ws://127.0.0.1:5512"}, Routes: []string{"10.4.0.0/16"}}
	for _, p := range []domain.Profile{
		{IPv4: "10.5.1.2/24"}, {Routes: []string{"10.4.2.0/24"}}, {Listeners: []string{"udp://127.0.0.1:5511"}},
		{SOCKS5Port: 5512}, {Forwards: []domain.PortForward{{Proto: "tcp", Bind: "127.0.0.1:5512"}}},
		{Features: domain.Features{Portal: domain.Portal{Enabled: true, Listen: "127.0.0.1:5511"}}},
	} {
		if resourceConflict(a, p) == "" {
			t.Fatal("conflict missed", p)
		}
	}
	if resourceConflict(a, domain.Profile{IPv4: "10.5.2.1", SOCKS5Port: 5511}) != "" {
		t.Fatal("disjoint addresses or transports blocked")
	}
}

func TestTargetRequired(t *testing.T) {
	s := testService(t)
	if res := s.Handle(context.Background(), request("no-id", "StopNetwork", struct{}{})); res.Error == nil || res.Error.Code != "INVALID_REQUEST" {
		t.Fatal(res)
	}
	for _, name := range []string{"office", "home"} {
		p, err := s.store.Save(domain.Profile{Name: name, NetworkName: name, DHCP: true}, "temporary", 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.store.SetAutoconnect(p.ID, true, p.Revision); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range s.store.List() {
		if !p.Autoconnect {
			t.Fatal("unrelated preference cleared")
		}
	}
}

// Exercise real, authenticated cores on loopback, without OS network changes.
func TestConcurrentCores(t *testing.T) {
	dir := os.Getenv("EASYTIER_TEST_AUTH_BIN")
	if dir == "" {
		t.Skip("needs authenticated binaries")
	}
	opts := Options{StateDir: t.TempDir(), BinaryDir: dir, NoTUN: true}
	if e := os.Chmod(opts.StateDir, 0700); e != nil {
		t.Fatal(e)
	}
	open := func() *Service {
		s, e := New(opts)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() {
			if e := s.Close(); e != nil {
				t.Error(e)
			}
		})
		return s
	}
	s := open()
	create := func(name, ip string) domain.Profile {
		p, e := s.store.Save(domain.Profile{Name: name, NetworkName: name, Hostname: name, IPv4: ip}, configstore.NewID(), 0)
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	a, b := create("office", "10.110.1.1/24"), create("home", "10.110.2.1/24")
	call := func(method string, p domain.Profile) {
		params := map[string]any{"profile_id": p.ID}
		if method != "StopNetwork" {
			params["expected_revision"] = p.Revision
		}
		if r := s.Handle(context.Background(), request(configstore.NewID(), method, params)); r.Error != nil {
			t.Fatal(method, r.Error)
		}
	}
	wait := func(p domain.Profile, want string) domain.NetworkState {
		t.Helper()
		deadline := time.Now().Add(25 * time.Second)
		for {
			state := s.Snapshot().Networks[p.ID]
			if state.ObservedState == want {
				return state
			}
			if state.ObservedState == "Failed" || time.Now().After(deadline) {
				t.Fatalf("%s expected %s got %+v", p.Name, want, state)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	call("StartNetwork", a)
	call("StartNetwork", b)
	clash := create("clash", "10.110.1.5")
	if r := s.Handle(context.Background(), request("clash", "StartNetwork", target{clash.ID, clash.Revision})); r.Error == nil || r.Error.Code != "NETWORK_RESOURCE_BUSY" {
		t.Fatal(r)
	}
	x, y := wait(a, "Running"), wait(b, "Running")
	if x.Node.InstanceID == "" || x.Node.InstanceID == y.Node.InstanceID || x.Node.Hostname != a.Name || y.Node.Hostname != b.Name {
		t.Fatal("identities mixed", x.Node, y.Node)
	}
	if s.networks[a.ID].path() == s.networks[b.ID].path() {
		t.Fatal("shared runtime path")
	}
	t.Log("both authenticated cores running")
	s.mu.Lock()
	proc := s.networks[a.ID].process
	s.mu.Unlock()
	if err := proc.Cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	wait(a, "Backoff")
	if wait(b, "Running").Node != y.Node {
		t.Fatal("crash propagated")
	}
	recovered := wait(a, "Running")
	if recovered.Node.InstanceID == x.Node.InstanceID {
		t.Fatal("crashed process was not replaced")
	}
	x = recovered
	t.Log("one core recovered independently")
	save := func(host, secret string, pending bool) {
		t.Helper()
		a.Hostname = host
		res := s.Handle(context.Background(), request(configstore.NewID(), "SaveProfile", map[string]any{
			"profile": a, "expected_revision": a.Revision, "secret": secret,
		}))
		if res.Error != nil {
			t.Fatal(res.Error)
		}
		a.Revision++
		office, home := wait(a, "Running"), wait(b, "Running")
		if office.ConfigPending != pending || home.ConfigPending || office.Node.InstanceID != x.Node.InstanceID || home.Node != y.Node {
			t.Fatal("save changed the wrong core or reported incorrect pending state")
		}
	}
	save(a.Name, "", false)
	save("renamed", "", true)
	save(a.Name, "", false)
	save(a.Name, configstore.NewID(), true)
	call("RestartNetwork", a)
	if next := wait(a, "Running"); next.ConfigPending || next.Node.InstanceID == x.Node.InstanceID || wait(b, "Running").Node != y.Node {
		t.Fatal("restart affected wrong network")
	}
	call("StopNetwork", a)
	wait(a, "Stopped")
	if _, e := os.Stat(s.networks[a.ID].path()); !os.IsNotExist(e) {
		t.Fatal("runtime file not removed")
	}
	if wait(b, "Running").Node != y.Node {
		t.Fatal("other instance lost")
	}
	call("StartNetwork", a)
	wait(a, "Running")
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	s = open()
	wait(a, "Running")
	wait(b, "Running")
	t.Log("both restored")
	call("RestartNetwork", a)
	call("StopNetwork", a)
	wait(a, "Stopped")
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	s = open()
	wait(b, "Running")
	if s.Snapshot().Networks[a.ID].ObservedState == "Running" || s.Snapshot().Operations[a.ID].Method != "StopNetwork" {
		t.Fatal("manual stop was disregarded")
	}
	call("StopNetwork", b)
	wait(b, "Stopped")
}
