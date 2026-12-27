// Package coreadapter is the only product layer that executes official Core and CLI binaries.
package coreadapter

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"easytier.desktop/internal/domain"
	"easytier.desktop/internal/platform"
	"easytier.desktop/internal/supervisor"
	"easytier.desktop/internal/version"
)

// EasyTier derives the Windows device GUID from this name. Keep it independent
// of the package, application version and editable network name.
func TUNName(profileID string) string {
	sum := sha256.Sum256([]byte(profileID))
	return "EasyTier-" + hex.EncodeToString(sum[:6])
}

func (a *Adapter) NoTUN() bool { return a.noTUN }

// WindowsManifestSHA256 is pinned by the desktop build.
var WindowsManifestSHA256 string

// DarwinManifestSHA256 is set only on the bundled macOS network helper.
var DarwinManifestSHA256 string

const wintunSHA256 = "e5da8447dc2c320edc0fc52fa01885c103de8c118481f683643cacc3220dafce"

// CanUseTUN is true only after Verify has checked the protected, build-pinned platform pair.
func (a *Adapter) CanUseTUN() bool {
	pinned := (runtime.GOOS == "windows" && WindowsManifestSHA256 != "") || (runtime.GOOS == "darwin" && DarwinManifestSHA256 != "")
	return pinned && a.trusted && !a.noTUN && a.SecureRPC()
}

// Adapter fixes executable paths and accepted commands at construction.
type Adapter struct {
	dir, core, cli string
	trusted, noTUN bool

	authMu       sync.Mutex
	authProtocol string
	tokens       map[string][]byte
}
type manifest struct {
	RPCAuthProtocol string    `json:"rpc_auth_protocol"`
	PatchRevision   string    `json:"patch_revision"`
	Version         string    `json:"version"`
	Core            string    `json:"core_sha256"`
	CLI             string    `json:"cli_sha256"`
	EasyTier        *manifest `json:"easytier"`
}

// New rejects unverified files and forbids untrusted production execution.
func New(dir string, trusted, noTUN bool) (*Adapter, error) {
	if !filepath.IsAbs(dir) {
		return nil, errors.New("binary directory must be absolute")
	}
	if !trusted && !noTUN {
		return nil, errors.New("untrusted binaries allowed only in no-TUN test harness")
	}
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	a := &Adapter{dir: dir, core: filepath.Join(dir, "easytier-core"+suffix), cli: filepath.Join(dir, "easytier-cli"+suffix), trusted: trusted, noTUN: noTUN, tokens: map[string][]byte{}}
	if e := a.Verify(); e != nil {
		return nil, e
	}
	return a, nil
}

// Verify confirms a fixed release pair and the integrity of protected executable files.
func (a *Adapter) Verify() error {
	for _, p := range []string{a.dir, filepath.Join(a.dir, "manifest.json"), a.core, a.cli} {
		if e := safePath(p, a.trusted); e != nil {
			return e
		}
	}
	b, e := os.ReadFile(filepath.Join(a.dir, "manifest.json"))
	if e != nil {
		return errors.New("binary manifest unavailable")
	}
	var m manifest
	if json.Unmarshal(b, &m) != nil {
		return errors.New("binary manifest invalid")
	}
	if m.EasyTier == nil {
		return errors.New("missing EasyTier manifest")
	}
	m = *m.EasyTier
	if strings.TrimPrefix(m.Version, "v") != version.Core {
		return errors.New("fixed upstream version mismatch")
	}
	hashes := map[string]string{a.core: m.Core, a.cli: m.CLI}
	if runtime.GOOS == "darwin" && a.trusted {
		if m.RPCAuthProtocol != "stdin-v1" || m.PatchRevision != "rpc-auth-v1" || fmt.Sprintf("%x", sha256.Sum256(b)) != DarwinManifestSHA256 {
			return errors.New("authenticated macOS Core manifest mismatched")
		}
	}
	if runtime.GOOS == "windows" && a.trusted {
		if m.RPCAuthProtocol != "stdin-v1" || m.PatchRevision != "rpc-auth-v1" || fmt.Sprintf("%x", sha256.Sum256(b)) != WindowsManifestSHA256 {
			return errors.New("authenticated Windows Core manifest not pinned or mismatched")
		}
		dll := filepath.Join(a.dir, "wintun.dll")
		if err := platform.SecurePath(dll); err != nil {
			return err
		}
		hashes[dll] = wintunSHA256
	}
	for p, h := range hashes {
		if len(h) != 64 {
			return errors.New("binary hash missing")
		}
		f, e := os.Open(p)
		if e != nil {
			return e
		}
		sum := sha256.New()
		_, e = io.Copy(sum, f)
		f.Close()
		if e != nil || hex.EncodeToString(sum.Sum(nil)) != strings.ToLower(h) {
			return errors.New("binary integrity mismatch")
		}
	}
	if m.RPCAuthProtocol != "stdin-v1" || m.PatchRevision != "rpc-auth-v1" {
		return errors.New("unknown RPC authentication patch")
	}
	a.authMu.Lock()
	a.authProtocol = m.RPCAuthProtocol
	a.authMu.Unlock()
	return nil
}
func safePath(path string, trusted bool) error {
	if trusted && runtime.GOOS == "windows" {
		return platform.SecurePath(path)
	}
	p := filepath.Clean(path)
	for {
		st, e := os.Lstat(p)
		if e != nil {
			return errors.New("protected path unavailable")
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return errors.New("symlink in protected path")
		}
		if trusted {
			if st.Mode().Perm()&0022 != 0 {
				return errors.New("protected path is writable")
			}
			if e = trustedOwner(st); e != nil {
				return e
			}
		}
		next := filepath.Dir(p)
		if next == p {
			break
		}
		p = next
	}
	return nil
}
func (a *Adapter) command(ctx context.Context, path string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = []string{"LANG=C", "LC_ALL=C", "RUST_BACKTRACE=0"}
	if runtime.GOOS == "windows" {
		// Apply to every Core and CLI invocation, including validation and polling.
		supervisor.Configure(cmd)
		if root := os.Getenv("SystemRoot"); root != "" {
			system := filepath.Join(root, "System32")
			cmd.Env = append(cmd.Env, "SystemRoot="+root, "WINDIR="+root,
				"PATH="+system+";"+root+";"+filepath.Join(system, "WindowsPowerShell", "v1.0"),
				"TEMP="+filepath.Join(root, "Temp"), "TMP="+filepath.Join(root, "Temp"))
		}
	}
	if runtime.GOOS == "darwin" {
		// Upstream invokes ifconfig and route by name.
		cmd.Env = append(cmd.Env, "PATH=/usr/bin:/bin:/usr/sbin:/sbin")
	}
	cmd.Dir = a.dir
	return cmd
}

// Process is a supervised child; no caller can replace its executable or arguments.
type Process struct {
	Cmd     *exec.Cmd
	Done    <-chan error
	cleanup func()
	control io.WriteCloser
	exited  <-chan struct{}
}

// Stop terminates the complete supervised child tree with a bounded grace period.
func (p *Process) Stop() error {
	// Windows hidden processes cannot receive a console Ctrl+C. Ask the
	// authenticated core to unwind before falling back to Job termination.
	if p.control != nil {
		if _, err := p.control.Write([]byte{'Q'}); err == nil {
			select {
			case <-p.exited:
				return nil
			case <-time.After(3 * time.Second):
			}
		}
	}
	return supervisor.Stop(p.Cmd, 3*time.Second)
}

// Start launches exactly the bundled core with a helper-owned private configuration.
func (a *Adapter) Start(ctx context.Context, configPath, rpc, device string, logSink io.Writer) (*Process, error) {
	if e := a.Verify(); e != nil {
		return nil, e
	}
	if !a.noTUN && !a.CanUseTUN() {
		return nil, errors.New("TUN requires a verified platform build")
	}
	args := []string{"--disable-env-parsing", "--config-file", configPath, "--rpc-portal", rpc, "--disable-upnp", "true"}
	if a.noTUN {
		args = append(args, "--no-tun", "true", "--no-listener", "--stun-servers", "--tcp-stun-servers", "--stun-servers-v6")
	} else if runtime.GOOS != "darwin" {
		if device == "" {
			return nil, errors.New("missing network device name")
		}
		args = append(args, "--dev-name", device)
	}
	cmd := a.command(ctx, a.core, args...)
	if runtime.GOOS == "windows" && !a.noTUN {
		cmd.Env = append(cmd.Env, "RUST_LOG=CORE=info,easytier_core::instance::manager=info,wintun=warn")
	}
	var token []byte
	var control io.WriteCloser
	if !a.SecureRPC() {
		return nil, errors.New("authenticated Core required")
	}
	token = make([]byte, 32)
	if _, e := rand.Read(token); e != nil {
		return nil, errors.New("RPC credential entropy unavailable")
	}
	a.authMu.Lock()
	a.tokens[rpc] = token
	a.authMu.Unlock()
	cmd.Env = append(cmd.Env, "EASYTIER_DESKTOP_RPC_AUTH=stdin-v1")
	if runtime.GOOS == "windows" {
		pipe, err := cmd.StdinPipe()
		if err != nil {
			a.releaseToken(rpc, token)
			return nil, err
		}
		control = pipe
	} else {
		cmd.Stdin = bytes.NewReader(token)
	}
	cmd.Stdout = logSink
	cmd.Stderr = logSink
	// Unix process supervision applies only to the long-running Core.
	if runtime.GOOS != "windows" {
		supervisor.Configure(cmd)
	}
	type started struct {
		process *Process
		err     error
	}
	ready := make(chan started, 1)
	// Linux parent-death signals track the creating OS thread. Keep that thread
	// alive until Wait completes, rather than allowing Go to retire it early.
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer a.releaseToken(rpc, token)
		if e := cmd.Start(); e != nil {
			ready <- started{err: errors.New("core start failed")}
			return
		}
		if control != nil {
			if _, err := control.Write(token); err != nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				ready <- started{err: errors.New("core initialization failed")}
				return
			}
		}
		cleanup, e := supervisor.Attach(cmd)
		if e != nil {
			_ = supervisor.Stop(cmd, time.Second)
			_ = cmd.Wait()
			ready <- started{err: errors.New("process supervision unavailable")}
			return
		}
		done := make(chan error, 1)
		exited := make(chan struct{})
		p := &Process{Cmd: cmd, Done: done, cleanup: cleanup, control: control, exited: exited}
		ready <- started{process: p}
		e = cmd.Wait()
		cleanup()
		close(exited)
		done <- e
		close(done)
	}()
	result := <-ready
	return result.process, result.err
}

type capped struct {
	bytes.Buffer
	limit    int
	exceeded bool
}

func (c *capped) Write(p []byte) (int, error) {
	if len(p) > c.limit-c.Len() {
		c.exceeded = true
		n := c.limit - c.Len()
		if n > 0 {
			_, _ = c.Buffer.Write(p[:n])
		}
		return len(p), nil
	}
	return c.Buffer.Write(p)
}

// Query invokes a hardcoded query verb with a timeout and bounded output.
func (a *Adapter) query(ctx context.Context, rpc, instance, verb string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	args := []string{"-p", rpc, "-i", instance, "-o", "json", verb}
	if verb != "vpn-portal" {
		args = append(args, map[string]string{"node": "info", "peer": "list", "stats": "show"}[verb])
	}
	cmd := a.command(ctx, a.cli, args...)
	if !a.SecureRPC() {
		return nil, errors.New("authenticated CLI required")
	}
	a.authMu.Lock()
	token := append([]byte(nil), a.tokens[rpc]...)
	a.authMu.Unlock()
	if len(token) != 32 {
		return nil, errors.New("RPC credential unavailable")
	}
	defer clear(token)
	cmd.Env = append(cmd.Env, "EASYTIER_DESKTOP_RPC_AUTH=stdin-v1")
	cmd.Stdin = bytes.NewReader(token)
	var out capped
	out.limit = 1 << 20
	cmd.Stdout = &out
	cmd.Stderr = io.Discard
	if e := cmd.Run(); e != nil {
		return nil, errors.New("upstream query failed")
	}
	if out.exceeded {
		return nil, errors.New("upstream output exceeded limit")
	}
	return out.Bytes(), nil
}

// Query returns only allowlisted fields; raw config never leaves this function.
func (a *Adapter) Query(ctx context.Context, rpc, instance string) (domain.Node, []domain.Peer, domain.Traffic, error) {
	b, e := a.query(ctx, rpc, instance, "node")
	if e != nil {
		return domain.Node{}, nil, domain.Traffic{}, e
	}
	n, e := ParseNode(b)
	if e == nil && n.InstanceID != instance {
		e = errors.New("instance identity mismatch")
	}
	if e != nil {
		return n, nil, domain.Traffic{}, e
	}
	b, e = a.query(ctx, rpc, instance, "peer")
	if e != nil {
		return n, nil, domain.Traffic{}, e
	}
	p, _, e := ParsePeers(b)
	if e != nil {
		return n, nil, domain.Traffic{}, e
	}
	b, e = a.query(ctx, rpc, instance, "stats")
	if e != nil {
		return n, p, domain.Traffic{}, e
	}
	t, e := ParseTraffic(b)
	return n, p, t, e
}

// Validate verifies the rendered configuration with the fixed core, without starting a network.
func (a *Adapter) Validate(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := a.command(ctx, a.core, "--disable-env-parsing", "--config-file", path, "--check-config")
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if cmd.Run() != nil {
		return errors.New("upstream rejected configuration")
	}
	return nil
}
func object(b []byte) (map[string]any, error) {
	if len(b) > 1<<20 {
		return nil, errors.New("oversized upstream JSON")
	}
	var m map[string]any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if d.Decode(&m) != nil || m == nil {
		return nil, errors.New("unexpected upstream JSON")
	}
	var x any
	if d.Decode(&x) != io.EOF {
		return nil, errors.New("trailing upstream JSON")
	}
	return m, nil
}
func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return string(x)
	case map[string]any:
		if s, ok := x["address"].(string); ok {
			return s
		}
	}
	return ""
}
func num(v any) uint64 {
	switch x := v.(type) {
	case json.Number:
		n, _ := strconv.ParseUint(string(x), 10, 64)
		return n
	case string:
		n, e := strconv.ParseUint(x, 10, 64)
		if e == nil {
			return n
		}
		parts := strings.Fields(x)
		if len(parts) != 2 {
			return 0
		}
		f, e := strconv.ParseFloat(parts[0], 64)
		if e != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 || f > 1e18 {
			return 0
		}
		units := map[string]float64{"B": 1, "kB": 1e3, "MB": 1e6, "GB": 1e9, "TB": 1e12}
		scale, ok := units[parts[1]]
		if !ok || f*scale > 1.8e19 {
			return 0
		}
		return uint64(f * scale)
	}
	return 0
}
func mapping(v any) map[string]any { m, _ := v.(map[string]any); return m }
func clean(s string) string {
	if len(s) > 256 {
		return ""
	}
	return strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, s)
}

// ParseNode explicitly drops configuration and credentials from official node output.
func ParseNode(b []byte) (domain.Node, error) {
	m, e := object(b)
	if e != nil {
		return domain.Node{}, e
	}
	if x := mapping(m["node_info"]); x != nil {
		m = x
	}
	n := domain.Node{InstanceID: clean(str(m["inst_id"])), Hostname: clean(str(m["hostname"])), IPv4: clean(str(m["ipv4_addr"])), PeerID: clean(str(m["peer_id"]))}
	if n.IPv4 == "" {
		n.IPv4 = clean(str(m["ipv4"]))
	}
	if n.PeerID == "" {
		return n, errors.New("node identity absent")
	}
	return n, nil
}

// ParsePeers keeps only public columns of the pinned CLI peer table. A
// relayed route can have no direct tunnel or link quality measurements.
func ParsePeers(b []byte) ([]domain.Peer, domain.Traffic, error) {
	if len(b) > 1<<20 {
		return nil, domain.Traffic{}, errors.New("oversized peer output")
	}
	var raw []map[string]any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if d.Decode(&raw) != nil || raw == nil {
		return nil, domain.Traffic{}, errors.New("peer schema mismatch")
	}
	var extra any
	if d.Decode(&extra) != io.EOF || len(raw) > 4096 {
		return nil, domain.Traffic{}, errors.New("peer output invalid")
	}
	peers := make([]domain.Peer, 0, len(raw))
	var traffic domain.Traffic
	for _, p := range raw {
		if str(p["cost"]) == "Local" {
			continue
		}
		item := domain.Peer{ID: clean(str(p["id"])), Hostname: clean(str(p["hostname"])), IPv4: clean(str(p["ipv4"])), RXBytes: num(p["rx_bytes"]), TXBytes: num(p["tx_bytes"])}
		item.Route = clean(str(p["cost"]))
		item.Protocol = clean(str(p["tunnel_proto"]))
		item.NAT = clean(str(p["nat_type"]))
		item.Version = clean(str(p["version"]))
		if loss, ok := strings.CutSuffix(str(p["loss_rate"]), "%"); ok {
			if v, err := strconv.ParseFloat(loss, 64); err == nil && v >= 0 && v <= 100 {
				item.Loss = fmt.Sprintf("%.1f%%", v)
			}
		}
		latency, err := strconv.ParseFloat(str(p["lat_ms"]), 64)
		if err == nil && latency >= 0 {
			item.LatencyMS = latency
			item.LatencyKnown = true
		}
		if math.IsNaN(latency) || math.IsInf(latency, 0) || item.LatencyMS < 0 {
			return nil, traffic, errors.New("invalid latency")
		}
		if item.ID == "" {
			return nil, traffic, errors.New("peer identity absent")
		}
		traffic.RXBytes += item.RXBytes
		traffic.TXBytes += item.TXBytes
		peers = append(peers, item)
	}
	return peers, traffic, nil
}

// RPCAddress is computed exclusively inside Helper; clients never choose it.
func RPCAddress(port int) string { return fmt.Sprintf("127.0.0.1:%d", port) }

// VerifyTrustedPath requires protected ownership and permissions all the way to filesystem root.
func VerifyTrustedPath(path string) error { return safePath(path, true) }

// ParseTraffic decodes exact counters from stats show instead of rounded peer-table strings.
func ParseTraffic(b []byte) (domain.Traffic, error) {
	if len(b) > 1<<20 {
		return domain.Traffic{}, errors.New("oversized stats")
	}
	var metrics []struct {
		Name  string      `json:"name"`
		Value json.Number `json:"value"`
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if d.Decode(&metrics) != nil || metrics == nil {
		return domain.Traffic{}, errors.New("stats schema mismatch")
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return domain.Traffic{}, errors.New("trailing stats data")
	}
	var out domain.Traffic
	seenRX, seenTX := false, false
	for _, m := range metrics {
		v := uint64(0)
		if m.Value != "" {
			n, e := strconv.ParseUint(string(m.Value), 10, 64)
			if e != nil {
				return out, errors.New("invalid traffic counter")
			}
			v = n
		}
		switch m.Name {
		case "traffic_bytes_rx":
			out.RXBytes += v
			seenRX = true
		case "traffic_bytes_tx":
			out.TXBytes += v
			seenTX = true
		}
	}
	if !seenRX || !seenTX {
		return out, errors.New("traffic counters absent")
	}
	return out, nil
}

// SecureRPC reports only the explicitly recognized authenticated binary-pair manifest.
func (a *Adapter) SecureRPC() bool {
	a.authMu.Lock()
	defer a.authMu.Unlock()
	return a.authProtocol == "stdin-v1"
}
func (a *Adapter) releaseToken(rpc string, token []byte) {
	if len(token) == 0 {
		return
	}
	a.authMu.Lock()
	defer a.authMu.Unlock()
	if stored := a.tokens[rpc]; len(stored) > 0 && &stored[0] == &token[0] {
		delete(a.tokens, rpc)
	}
	clear(token)
}

// PortalConfig never returns the aggregate portal response or other clients' keys.
func (a *Adapter) PortalConfig(ctx context.Context, rpc, instance, name string) (string, error) {
	if !a.SecureRPC() || name == "" {
		return "", errors.New("authenticated portal required")
	}
	b, e := a.query(ctx, rpc, instance, "vpn-portal")
	if e != nil {
		return "", e
	}
	defer clear(b)
	var resp struct {
		Clients []struct {
			Name   string
			Config string `json:"client_config"`
		}
	}
	if json.Unmarshal(b, &resp) == nil {
		for _, c := range resp.Clients {
			if c.Name == name && strings.HasPrefix(c.Config, "[Interface]\nPrivateKey = ") && strings.Contains(c.Config, "\n[Peer]\n") && len(c.Config) < 32768 {
				return c.Config, nil
			}
		}
	}
	return "", errors.New("client unavailable")
}
