//go:build windows

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"easytier.desktop/internal/configstore"
	"easytier.desktop/internal/coreadapter"
	"easytier.desktop/internal/domain"
	"easytier.desktop/internal/ipc"
	"easytier.desktop/internal/service"
	desktop "easytier.desktop/ui"
	"golang.org/x/sys/windows"
)

// The elevated, opt-in test uses the same authenticated pipe, protected
// workspace and TUN lifecycle as the GUI. Only the companion uses no-TUN.
func selfTest() error {
	nics, err := net.Interfaces()
	if err != nil {
		return err
	}
	_, subnet, _ := net.ParseCIDR("10.174.8.0/23")
	for _, nic := range nics {
		if strings.HasPrefix(nic.Name, "EasyTier-") {
			return errors.New("test adapter already exists")
		}
		addrs, err := nic.Addrs()
		if err != nil {
			return err
		}
		for _, addr := range addrs {
			if a, ok := addr.(*net.IPNet); ok && (subnet.Contains(a.IP) || a.Contains(subnet.IP)) {
				return errors.New("test subnet in use")
			}
		}
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	addr := l.Addr().String()
	var data [34]byte
	binary.BigEndian.PutUint16(data[:], uint16(l.Addr().(*net.TCPAddr).Port))
	rand.Read(data[2:])
	second, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		l.Close()
		return err
	}
	otherAddr := second.Addr().String()
	var other [34]byte
	binary.BigEndian.PutUint16(other[:], uint16(second.Addr().(*net.TCPAddr).Port))
	rand.Read(other[2:])
	second.Close()
	l.Close()
	var nonce [16]byte
	rand.Read(nonce[:])
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "--self-test", strconv.Itoa(os.Getpid()), hex.EncodeToString(nonce[:]))
	cmd.Stdin = bytes.NewReader(append(data[:], other[:]...))
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		return err
	}
	// The helper observes parent exit and tears down both nodes afterwards.
	pid := uint32(cmd.Process.Pid)
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	go cmd.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	defer cancel()
	client := ipc.NewSession(nonce, pid, handle)
	for deadline := time.Now().Add(35 * time.Second); ; time.Sleep(250 * time.Millisecond) {
		err = client.Call(ctx, "Hello", struct{}{}, nil)
		if err == nil {
			break
		}
		if time.Now().After(deadline) || strings.Contains(err.Error(), "HELPER_EXITED") {
			return err
		}
	}
	fmt.Println("PASS protected extraction, authenticated RPC and IPC")
	session := configstore.NewID()
	presence := func(foreground bool) error {
		return client.Call(ctx, "SetPresence", map[string]any{"session_id": session, "foreground": foreground}, nil)
	}
	if err = presence(true); err != nil {
		return err
	}
	p := domain.Profile{SecureMode: true, Name: "self-test", Hostname: "desktop-test", NetworkName: hex.EncodeToString(data[2:18]), IPv4: "10.174.8.1/24", Flags: domain.NetworkFlags{MTU: 1360, LatencyFirst: true, Compression: "Lzo", UDPFEC: true}, ManualRoutes: true, Listeners: []string{"tcp://" + addr}}
	portal, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	p.Flags.ThreadCount = 3
	p.Features.Portal = domain.Portal{Enabled: true, Listen: portal.LocalAddr().String(), Clients: []domain.Client{{Name: "phone", IP: "10.174.8.3/24"}}}
	portal.Close()
	p.Features.DNS.Domain = "mesh.test"
	p.Features.Chains = []domain.Chain{{Name: "test", Direction: 1, Enabled: true, Default: 1, Rules: []domain.Rule{{Name: "drop-test", Protocol: 2, Action: 2, Ports: []string{"43210"}, Enabled: true}}}}
	// Reserve distinct ephemeral loopback ports. The test never listens on a LAN.
	target, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return err
	}
	defer target.Close()
	proxy, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	forward, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		proxy.Close()
		return err
	}
	p.SOCKS5Port = uint16(proxy.Addr().(*net.TCPAddr).Port)
	p.Forwards = []domain.PortForward{{Comment: "本机转发测试", Proto: "tcp", Bind: forward.Addr().String(), Destination: fmt.Sprintf("10.174.8.2:%d", target.Addr().(*net.TCPAddr).Port)}}
	p.Policy.Receive = new(int64(10485760))
	proxy.Close()
	forward.Close()
	var saved struct{ Profile domain.Profile }
	if err = client.Call(ctx, "SaveProfile", map[string]any{"profile": p, "secret": hex.EncodeToString(data[18:])}, &saved); err != nil {
		return err
	}
	var profiles struct{ Profiles []domain.Profile }
	if err = client.Call(ctx, "ListProfiles", struct{}{}, &profiles); err != nil {
		return err
	}
	if len(profiles.Profiles) != 1 || profiles.Profiles[0].ID != saved.Profile.ID || !profiles.Profiles[0].HasSecret || profiles.Profiles[0].Flags != p.Flags || !profiles.Profiles[0].ManualRoutes {
		return errors.New("profile readback failed")
	}
	got := profiles.Profiles[0]
	if !got.Features.Portal.Enabled || len(got.Features.Chains) != 1 || !got.SecureMode || got.SOCKS5Port != p.SOCKS5Port || len(got.Forwards) != 1 || got.Forwards[0] != p.Forwards[0] || got.Policy.Receive == nil || *got.Policy.Receive != *p.Policy.Receive {
		return errors.New("gateway readback failed")
	}
	var backup struct {
		TOML []byte `json:"toml"`
	}
	if err = client.Call(ctx, "ExportTOML", map[string]any{"profile_id": got.ID, "expected_revision": got.Revision, "include_secrets": true}, &backup); err != nil {
		return err
	}
	imported, secret, importErr := configstore.Import(string(backup.TOML))
	keys, keyErr := configstore.ImportKeys(string(backup.TOML))
	clear(backup.TOML)
	if importErr != nil || keyErr != nil || keys.Portal == "" || secret != hex.EncodeToString(data[18:]) || imported.Flags != p.Flags || !imported.ManualRoutes || !imported.Features.Portal.Enabled {
		return errors.New("TOML backup round trip failed")
	}
	fmt.Println("PASS authenticated TOML export and import")
	if err = client.Call(ctx, "StartNetwork", map[string]any{"profile_id": saved.Profile.ID, "expected_revision": saved.Profile.Revision}, nil); err != nil {
		return err
	}
	var extra struct{ Profile domain.Profile }
	extraProfile := domain.Profile{SecureMode: true, Name: "second-test", Hostname: "second-test", NetworkName: hex.EncodeToString(other[2:18]), IPv4: "10.174.9.1/24", Listeners: []string{"tcp://" + otherAddr}}
	if err = client.Call(ctx, "SaveProfile", map[string]any{"profile": extraProfile, "secret": hex.EncodeToString(other[18:])}, &extra); err != nil {
		return err
	}
	otherTarget := map[string]any{"profile_id": extra.Profile.ID, "expected_revision": extra.Profile.Revision}
	if err = client.Call(ctx, "StartNetwork", otherTarget, nil); err != nil {
		return err
	}
	var firstInstance, secondInstance string
	stopping, transferred := false, false
	last := ""
	for ctx.Err() == nil {
		// Decode the same public data the desktop renders.
		var snap desktop.Snapshot
		if err = client.Call(ctx, "Snapshot", struct{}{}, &snap); err != nil {
			return err
		}
		s := snap.Networks[got.ID]
		if s == nil {
			return errors.New("missing test network")
		}
		if s.ObservedState != last {
			fmt.Println(s.ObservedState, s.Node.IPv4)
			last = s.ObservedState
		}
		if last == "Failed" {
			return errors.New(s.LastError)
		}
		otherState := snap.Networks[extra.Profile.ID]
		if otherState == nil {
			return errors.New("missing second network")
		}
		if otherState.ObservedState == "Failed" {
			return errors.New(otherState.LastError)
		}
		if stopping && last == "Stopped" {
			if otherState.ObservedState == "Stopped" {
				return nil
			}
			if otherState.ObservedState == "Running" {
				if err = checkTransfer(ctx, "10.174.9."); err != nil {
					return fmt.Errorf("surviving network: %w", err)
				}
				fmt.Println("PASS second tunnel transfers after first stopped")
				if err = client.Call(ctx, "StopNetwork", map[string]string{"profile_id": extra.Profile.ID}, nil); err != nil {
					return err
				}
			}
			time.Sleep(200 * time.Millisecond)
			continue
		}
		if otherState.ObservedState != "Running" || len(otherState.Peers) != 1 || otherState.Peers[0].IPv4 != "10.174.9.2" {
			time.Sleep(200 * time.Millisecond)
			continue
		}
		if !stopping && last == "Running" && strings.Split(s.Node.IPv4, "/")[0] == strings.Split(p.IPv4, "/")[0] {
			for _, peer := range s.Peers {
				if peer.Hostname == "companion" && peer.IPv4 == "10.174.8.2" {
					if secondInstance == "" {
						for _, id := range []string{got.ID, extra.Profile.ID} {
							nic, err := net.InterfaceByName(coreadapter.TUNName(id))
							if err != nil || !strings.HasPrefix(nic.Name, "EasyTier-") || len(nic.Name) != len("EasyTier-")+12 {
								return errors.New("unexpected Windows adapter name")
							}
							fmt.Println("PASS Windows adapter", nic.Name)
						}
						if s.Node.InstanceID == "" || otherState.Node.InstanceID == "" || s.Node.InstanceID == otherState.Node.InstanceID {
							return errors.New("network identity collision")
						}
						if err = checkTransfer(ctx, "10.174.9."); err != nil {
							return fmt.Errorf("second tunnel: %w", err)
						}
						if err = checkTransfer(ctx, "10.174.8."); err != nil {
							return fmt.Errorf("first tunnel: %w", err)
						}
						fmt.Println("PASS concurrent Wintun adapters and isolated peer traffic")
						firstInstance, secondInstance = s.Node.InstanceID, otherState.Node.InstanceID
						if err = client.Call(ctx, "RestartNetwork", otherTarget, nil); err != nil {
							return err
						}
						break
					}
					if secondInstance == otherState.Node.InstanceID {
						break
					}
					if firstInstance != s.Node.InstanceID {
						return errors.New("restart affected unrelated tunnel")
					}
					if !transferred {
						fmt.Println("PASS restart second independently")
						if s.PeersTotal != 1 || s.SampledAt == "" || peer.ID == "" || peer.Route != "p2p" || !strings.Contains(strings.ToLower(peer.Protocol), "tcp") || !peer.LatencyKnown || peer.Loss == "" || peer.Version == "" {
							return errors.New("incomplete desktop peer sample")
						}
						fmt.Println("PASS Wintun and peer", peer.IPv4)
						fmt.Println("PASS desktop peer fields", peer.Hostname, peer.Route, peer.Protocol, peer.Latency, "ms", peer.Loss, peer.NAT, peer.Version)
						if err = presence(false); err != nil {
							return err
						}
						var bg desktop.Snapshot
						if err = client.Call(ctx, "Snapshot", struct{}{}, &bg); err != nil {
							return err
						}
						if bg.Networks[got.ID] == nil || bg.Networks[got.ID].ObservedState != "Running" || bg.SamplingIntervalSeconds != 10 {
							return errors.New("background connection lost")
						}
						if err = checkTransfer(ctx, "10.174.8."); err != nil {
							return fmt.Errorf("tunnel transfer: %w", err)
						}
						fmt.Println("PASS TCP payload round trip via Wintun in background")
						if err = checkGateway(target, proxy.Addr().String(), p.Forwards[0].Bind); err != nil {
							return fmt.Errorf("gateway: %w", err)
						}
						fmt.Println("PASS SOCKS5 handshake and TCP forward via virtual peer")
						if err = presence(true); err != nil {
							return err
						}
						transferred = true
						break
					}
					if snap.SamplingIntervalSeconds != 2 || s.Traffic.RX == 0 || s.Traffic.TX == 0 {
						break
					}
					fmt.Println("PASS traffic rx", s.Traffic.RX, "tx", s.Traffic.TX)
					// A GUI startup preference must not restart the running core or
					// prevent portal export using the newly saved revision.
					var updated struct {
						Profile domain.Profile
						Pending bool `json:"config_pending"`
					}
					if err = client.Call(ctx, "SetAutoconnect", map[string]any{"profile_id": got.ID, "expected_revision": got.Revision, "enabled": true}, &updated); err != nil {
						return err
					}
					if !updated.Profile.Autoconnect || updated.Profile.ID != got.ID || updated.Pending || updated.Profile.Revision != got.Revision+1 {
						return errors.New("startup preference did not apply independently")
					}
					got = updated.Profile
					fmt.Println("PASS startup preference saved without pending runtime changes")
					var result struct{ Config string }
					if err = client.Call(ctx, "ExportPortalClient", map[string]any{"profile_id": got.ID, "expected_revision": got.Revision, "name": "phone"}, &result); err != nil {
						return err
					}
					if !strings.Contains(result.Config, "Address = 10.174.8.3/32") || !strings.Contains(result.Config, p.Features.Portal.Listen) {
						return errors.New("portal profile mismatch")
					}
					fmt.Println("PASS authenticated WireGuard client export with ACL and 3 worker threads")
					if err = client.Call(ctx, "StopNetwork", map[string]string{"profile_id": got.ID}, nil); err != nil {
						return err
					}
					stopping = true
					break
				}
			}
		}
		time.Sleep(400 * time.Millisecond)
	}
	return ctx.Err()
}

func startTestPeer(ctx context.Context, root, prefix string) (*coreadapter.Process, error) {
	// Ephemeral network credentials travel only over the inherited stdin pipe.
	var data [34]byte
	if _, err := io.ReadFull(os.Stdin, data[:]); err != nil {
		return nil, err
	}
	endpoint := fmt.Sprintf("tcp://127.0.0.1:%d", binary.BigEndian.Uint16(data[:]))
	p := domain.Profile{SecureMode: true, Name: "companion", Flags: domain.NetworkFlags{SingleThread: true}, NetworkName: hex.EncodeToString(data[2:18]), Hostname: "companion", IPv4: prefix + "2", Peers: []string{endpoint}}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	rpc := l.Addr().String()
	l.Close()
	b, err := configstore.Render(p, hex.EncodeToString(data[18:]), service.UUID(configstore.NewID()), rpc, true)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(root, "state", "companion-"+prefix+"toml")
	if err = configstore.AtomicWrite(path, b); err != nil {
		return nil, err
	}
	a, err := coreadapter.New(filepath.Join(root, "bin"), true, true)
	if err != nil {
		return nil, err
	}
	return a.Start(ctx, path, rpc, "", io.Discard)
}

// EasyTier forwards connections to a no-TUN peer's virtual IP to its loopback.
// Check both directions with fresh data, without opening a LAN listener.
func checkTransfer(ctx context.Context, prefix string) error {
	l, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return err
	}
	defer l.Close()
	dst := net.JoinHostPort(prefix+"2", strconv.Itoa(l.Addr().(*net.TCPAddr).Port))
	dialer := net.Dialer{Timeout: 6 * time.Second, LocalAddr: &net.TCPAddr{IP: net.ParseIP(prefix + "1")}}
	client, err := dialer.DialContext(ctx, "tcp4", dst)
	if err != nil {
		return err
	}
	defer client.Close()
	return exchange(l, client)
}

func checkGateway(target *net.TCPListener, proxy, forward string) error {
	c, err := net.DialTimeout("tcp4", proxy, 5*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err = c.Write([]byte{5, 1, 0}); err != nil {
		return err
	}
	var reply [2]byte
	if _, err = io.ReadFull(c, reply[:]); err != nil || reply != [2]byte{5, 0} {
		return errors.New("invalid SOCKS5 greeting")
	}
	client, err := net.DialTimeout("tcp4", forward, 5*time.Second)
	if err != nil {
		return err
	}
	defer client.Close()
	return exchange(target, client)
}

func exchange(l *net.TCPListener, client net.Conn) error {
	var err error
	deadline := time.Now().Add(6 * time.Second)
	client.SetDeadline(deadline)
	l.SetDeadline(deadline)
	var sent, got [4096]byte
	rand.Read(sent[:])
	if _, err = client.Write(sent[:]); err != nil {
		return err
	}
	server, err := l.Accept()
	if err != nil {
		return err
	}
	defer server.Close()
	server.SetDeadline(deadline)
	if _, err = io.ReadFull(server, got[:]); err != nil {
		return err
	}
	if got != sent {
		return errors.New("request mismatch")
	}
	rand.Read(sent[:])
	if _, err = server.Write(sent[:]); err != nil {
		return err
	}
	if _, err = io.ReadFull(client, got[:]); err != nil {
		return err
	}
	if got != sent {
		return errors.New("reply mismatch")
	}
	return nil
}
