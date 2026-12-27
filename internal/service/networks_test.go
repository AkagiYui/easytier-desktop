package service

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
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
	if runtime.GOOS != "linux" {
		s = open()
		if s.Snapshot().Networks[a.ID].DesiredState == "Running" || s.Snapshot().Networks[b.ID].DesiredState == "Running" {
			t.Fatal("previous manual connections were replayed")
		}
		return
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

// A session helper must not inherit the previous run's manual connections or
// disconnections. Use real authenticated cores on loopback, never a TUN.
func TestGUIStartupNetworks(t *testing.T) {
	bin := os.Getenv("EASYTIER_TEST_AUTH_BIN")
	if bin == "" {
		t.Skip("needs authenticated binaries")
	}
	root := t.TempDir()
	profiles, err := configstore.New(filepath.Join(root, "profiles"))
	if err != nil {
		t.Fatal(err)
	}
	create := func(name, address string) domain.Profile {
		p, err := profiles.Save(domain.Profile{Name: name, Hostname: name, NetworkName: name, IPv4: address}, configstore.NewID(), 0)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	a := create("office", "10.110.1.1/24")
	b := create("home", "10.110.2.1/24")
	c := create("manual", "10.110.3.1/24")
	open := func() *Service {
		s, err := New(Options{Profiles: profiles, BinaryDir: bin, StateDir: filepath.Join(t.TempDir(), "runtime"), NoTUN: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := s.Close(); err != nil {
				t.Error(err)
			}
		})
		return s
	}
	s := open()
	call := func(method string, p *domain.Profile, auto bool) {
		t.Helper()
		args := map[string]any{"profile_id": p.ID}
		if method != "StopNetwork" {
			args["expected_revision"] = p.Revision
		}
		if method == "SetAutoconnect" {
			args["enabled"] = auto
		}
		if res := s.Handle(context.Background(), request(configstore.NewID(), method, args)); res.Error != nil {
			t.Fatal(method, res.Error)
		}
		if method == "SetAutoconnect" {
			p.Revision++
		}
	}
	wait := func(p domain.Profile, want string) domain.NetworkState {
		t.Helper()
		until := time.Now().Add(25 * time.Second)
		for {
			n := s.Snapshot().Networks[p.ID]
			if n.ObservedState == want {
				return n
			}
			if n.ObservedState == "Failed" || time.Now().After(until) {
				t.Fatalf("%s: wanted %s, got %s %s", p.Name, want, n.ObservedState, n.LastError)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	call("SetAutoconnect", &a, true)
	call("SetAutoconnect", &b, true)
	if len(s.Snapshot().Networks) != 0 {
		t.Fatal("setting preferences connected a network")
	}
	call("StartNetwork", &c, false)
	wait(c, "Running")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	x := wait(a, "Running")
	wait(b, "Running")
	if len(s.Snapshot().Networks) != 2 {
		t.Fatal("manually started network carried over")
	}
	call("SetAutoconnect", &a, false)
	if n := wait(a, "Running"); n.ConfigPending || n.Node.InstanceID != x.Node.InstanceID {
		t.Fatal("preference change affected active connection")
	}
	call("StopNetwork", &b, false)
	wait(b, "Stopped")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	wait(b, "Running")
	if len(s.Snapshot().Networks) != 1 {
		t.Fatal("manual stop or start overrode user choices")
	}
}
