package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"easytier.desktop/internal/configstore"
	"easytier.desktop/internal/coreadapter"
	"easytier.desktop/internal/diagnostics"
	"easytier.desktop/internal/domain"
	"easytier.desktop/internal/protocol"
)

// Service.mu protects admission, reservations and published state. lifeMu
// serializes process work only for this profile, never across networks.
type networkRuntime struct {
	*Service
	id            string
	lifeMu        sync.Mutex
	state         domain.NetworkState
	profile       domain.Profile
	appliedConfig [sha256.Size]byte
	retiring      *domain.Profile
	process       *coreadapter.Process
	rpc, instance string
	assigned      string
	run           context.Context
	abort         context.CancelFunc
	failures      int
	sampling      bool
}

func (s *Service) networkLocked(id string) *networkRuntime {
	n := s.networks[id]
	if n == nil {
		n = &networkRuntime{Service: s, id: id, state: domain.NetworkState{ObservedState: "Stopped", DesiredState: "Stopped"}}
		s.networks[id] = n
	}
	return n
}

func (n *networkRuntime) busyLocked() bool {
	return n.process != nil || (n.state.ObservedState != "Stopped" && n.state.ObservedState != "Failed")
}

func (n *networkRuntime) device() string { return coreadapter.TUNPrefix + "-" + n.id }

func (n *networkRuntime) path() string {
	return filepath.Join(n.opts.StateDir, "runtime-"+n.id+".toml")
}

func (n *networkRuntime) log(level, message string) { n.logFor(n.id, level, message) }

// Each saved intent applies to its own network. An explicit stop survives
// helper restarts until reboot, without suppressing other boot preferences.
func recoveryTargets(profiles []domain.Profile, saved desired, boot string) []domain.Profile {
	var out []domain.Profile
	if boot == "" {
		return nil
	}
	for _, p := range profiles {
		enabled := p.Autoconnect
		if run, ok := saved.Networks[p.ID]; ok && saved.BootID == boot {
			enabled = run
		}
		if enabled {
			out = append(out, p)
		}
	}
	return out
}

func (s *Service) restore() {
	if !s.startAllowed() || s.adapterErr != nil {
		return
	}
	profiles := s.store.List()
	if s.opts.Profiles != nil {
		// Each GUI launch owns a fresh helper. Only explicit profile preferences
		// carry across launches, even within the same OS boot.
		for _, p := range profiles {
			if p.Autoconnect {
				s.restoreProfile(p)
			}
		}
		return
	}
	var saved desired
	path := filepath.Join(s.opts.StateDir, "desired.json")
	if err := readPrivateJSON(path, 16<<10, &saved); err != nil || (saved.BootID != "" && saved.Networks == nil) {
		s.log("error", "恢复记录不可读，已禁止自动启动")
		return
	}
	for _, p := range recoveryTargets(profiles, saved, bootID()) {
		s.restoreProfile(p)
	}
}

func (s *Service) restoreProfile(p domain.Profile) {
	s.mu.Lock()
	n := s.networkLocked(p.ID)
	if reason := s.conflictLocked(p); reason != "" {
		n.state.ObservedState = "Failed"
		n.state.LastError = reason
		s.mu.Unlock()
		n.log("error", reason)
		return
	}
	n.launchLocked(p, "StartNetwork")
	s.mu.Unlock()
}

func (s *Service) persistLocked(id string, enabled bool) error {
	if s.opts.Profiles != nil {
		return nil
	}
	d := desired{Networks: map[string]bool{}, BootID: bootID()}
	for k, n := range s.networks {
		d.Networks[k] = n.state.DesiredState == "Running"
	}
	d.Networks[id] = enabled
	b, _ := json.Marshal(d)
	return configstore.AtomicWrite(filepath.Join(s.opts.StateDir, "desired.json"), b)
}

func accepted(r protocol.Request, op string) protocol.Response {
	return protocol.Response{ID: r.ID, Result: map[string]any{"operation_id": op}}
}

func (s *Service) startNetwork(r protocol.Request, p domain.Profile) protocol.Response {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.networkLocked(p.ID)
	if n.state.ObservedState == "Running" && r.Method == "StartNetwork" {
		return accepted(r, s.snap.Operations[n.id].ID)
	}
	if n.busyLocked() && n.state.ObservedState != "Running" {
		return failure(r.ID, "BUSY", "此网络已有操作进行中，请先完成停止")
	}
	if reason := s.conflictLocked(p); reason != "" {
		return failure(r.ID, "NETWORK_RESOURCE_BUSY", reason)
	}
	if err := s.persistLocked(p.ID, true); err != nil {
		return failure(r.ID, "STORAGE_ERROR", "状态无法保存")
	}
	return accepted(r, n.launchLocked(p, r.Method))
}

func (n *networkRuntime) launchLocked(p domain.Profile, method string) string {
	if n.abort != nil {
		n.abort()
	}
	if n.process != nil {
		old := n.reservationLocked()
		n.retiring = &old
	}
	n.profile = p
	n.assigned = ""
	n.failures = 0
	n.state = domain.NetworkState{DesiredState: "Running", ObservedState: "Starting"}
	run, cancel := context.WithCancel(n.ctx)
	n.run, n.abort = run, cancel
	op := n.beginLocked(method, n.id)

	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		n.lifeMu.Lock()
		defer n.lifeMu.Unlock()
		err := run.Err()
		if err == nil && method == "RestartNetwork" {
			err = n.stop(false)
		}
		if err == nil {
			err = n.start(run)
		}
		n.finish(op, err)
	}()
	return op
}

func (s *Service) stopNetwork(r protocol.Request, id string) protocol.Response {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.networkLocked(id)
	if n.state.ObservedState == "Stopping" && n.state.DesiredState == "Stopped" {
		return accepted(r, s.snap.Operations[n.id].ID)
	}
	persistErr := s.persistLocked(id, false)
	if n.state.ObservedState == "Stopped" && n.process == nil {
		if persistErr != nil {
			return failure(r.ID, "STORAGE_ERROR", "停止意图未能保存")
		}
		return protocol.Response{ID: r.ID, Result: map[string]any{"already_stopped": true, "operation_id": ""}}
	}
	if n.abort != nil {
		n.abort()
	}
	n.state.DesiredState = "Stopped"
	n.state.ObservedState = "Stopping"
	op := s.beginLocked(r.Method, id)

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		n.lifeMu.Lock()
		defer n.lifeMu.Unlock()
		err := n.stop(true)
		if err == nil && persistErr != nil {
			err = errStopPersistence
			n.log("error", "核心已停止，但停止意图无法保存，修复存储后重试")
		}
		s.finish(op, err)
	}()
	return accepted(r, op)
}

func (n *networkRuntime) clearSampleLocked() {
	n.state.Node = domain.Node{}
	n.state.Peers = []domain.Peer{}
	n.state.Traffic = domain.Traffic{}
	n.state.SampledAt = ""
}

func (n *networkRuntime) fail(message string) {
	n.mu.Lock()
	if n.state.DesiredState != "Running" {
		n.mu.Unlock()
		return
	}
	n.state.ObservedState = "Failed"
	n.state.LastError = message
	n.clearSampleLocked()
	n.advanceLocked("state")
	n.mu.Unlock()
	n.log("error", message)
}

func UUID(id string) string {
	return id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
}

// Compare the exact core input, including inherited keys, without keeping
// another plaintext copy or exposing any fingerprint to the UI. Caller holds mu.
func (n *networkRuntime) checkConfigLocked() {
	p, secret, err := n.store.Get(n.id)
	n.state.ConfigPending = true
	if err != nil {
		return
	}
	if p.Revision != n.profile.Revision {
		keys, err := n.store.Keys(p)
		if err != nil {
			return
		}
		data, err := keys.Render(p, secret, n.instance, n.rpc, n.opts.NoTUN)
		if err != nil || sha256.Sum256(data) != n.appliedConfig {
			return
		}
		// An equivalent save is also valid for revision-checked portal export.
		n.profile = p
	}
	n.state.ConfigPending = false
}

func (n *networkRuntime) start(run context.Context) error {
	if run.Err() != nil {
		return run.Err()
	}
	n.mu.Lock()
	expected := n.profile.Revision
	n.mu.Unlock()
	p, secret, e := n.store.Get(n.id)
	if e == nil && p.Revision != expected {
		e = configstore.ErrConflict
	}
	if e != nil {
		n.fail("配置不可用")
		return e
	}
	n.mu.Lock()
	if run.Err() != nil || n.state.DesiredState != "Running" {
		n.mu.Unlock()
		return errors.New("start canceled")
	}
	n.mu.Unlock()
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		n.fail("本地管理端点不可用")
		return e
	}
	port := l.Addr().(*net.TCPAddr).Port
	rpc := coreadapter.RPCAddress(port)
	n.mu.Lock()
	for _, other := range n.networks {
		if other != n && other.rpc == rpc {
			n.mu.Unlock()
			l.Close()
			n.fail("本地管理端口冲突")
			return errors.New("RPC port reserved")
		}
	}
	n.rpc = rpc
	n.mu.Unlock()
	l.Close()
	defer func() {
		n.mu.Lock()
		if n.process == nil {
			n.rpc = ""
			_ = os.Remove(n.path())
		}
		n.mu.Unlock()
	}()
	instance := UUID(configstore.NewID())
	keys, e := n.store.Keys(p)
	if e != nil {
		n.fail("配置已更改，请重新连接")
		return e
	}
	b, e := keys.Render(p, secret, instance, rpc, n.opts.NoTUN)
	if e != nil {
		n.fail("配置渲染失败")
		return e
	}
	path := n.path()
	if e = configstore.AtomicWrite(path, b); e != nil {
		n.fail("运行配置写入失败")
		return e
	}
	if e = n.adapter.Validate(run, path); e != nil {
		n.fail("核心拒绝运行配置")
		return e
	}
	n.mu.Lock()
	if run.Err() != nil || n.state.DesiredState != "Running" {
		n.mu.Unlock()
		return errors.New("start canceled")
	}
	n.mu.Unlock()
	sensitive := []string{keys.Portal}
	for _, value := range keys.Groups {
		sensitive = append(sensitive, value)
	}
	proc, e := n.adapter.Start(context.WithoutCancel(n.ctx), path, rpc, n.device(), diagnostics.NewWriter(secret, func(message string) { n.log("info", message) }, sensitive...))
	if e != nil {
		n.fail("核心启动失败")
		return e
	}
	n.mu.Lock()
	n.process = proc
	n.instance = instance
	n.mu.Unlock()
	deadline := time.Now().Add(12 * time.Second)
	if !n.opts.NoTUN {
		deadline = time.Now().Add(45 * time.Second)
	}
	waitingForTUN := false
	for time.Now().Before(deadline) {
		select {
		case <-proc.Done:
			n.mu.Lock()
			n.process = nil
			n.mu.Unlock()
			n.fail("核心在就绪前退出")
			return errors.New("core exited")
		default:
		}
		node, peers, traffic, e := n.adapter.Query(run, rpc, instance)
		waitingForTUN = e == nil && !n.opts.NoTUN && !interfaceReady(node.IPv4, n.device())
		if e == nil && !waitingForTUN && (p.Hostname == "" || node.Hostname == p.Hostname) {
			n.mu.Lock()
			if run.Err() != nil {
				n.mu.Unlock()
				return run.Err()
			}
			if reason := n.addressConflictLocked(p, node.IPv4); reason != "" {
				n.mu.Unlock()
				if err := n.stop(false); err != nil {
					return err
				}
				n.fail(reason)
				return errors.New("address conflict")
			}
			n.appliedConfig = sha256.Sum256(b)
			n.checkConfigLocked() // A save can race with core startup.
			n.state.ObservedState = "Running"
			n.state.LastError = ""
			n.state.Node = node
			if node.IPv4 != "" {
				n.assigned = node.IPv4
			}
			n.state.Peers = peers
			n.state.Traffic = traffic
			n.state.SampledAt = time.Now().UTC().Format(time.RFC3339Nano)
			n.advanceLocked("state")
			n.mu.Unlock()
			n.log("info", "核心已通过管理接口就绪检查")
			n.wg.Add(1)
			go n.watch(proc, run)
			return nil
		}
		select {
		case <-run.Done():
			return run.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	if err := n.stop(false); err != nil {
		return err
	}
	if waitingForTUN {
		n.fail("虚拟网卡尚未获得地址，请检查虚拟网卡权限和地址分配设置")
	} else {
		n.fail("核心就绪检查超时")
	}
	return errors.New("readiness timeout")
}

func (n *networkRuntime) stop(clear bool) error {
	n.mu.Lock()
	p := n.process
	n.process = nil
	n.clearSampleLocked()
	n.mu.Unlock()
	var e error
	if p != nil {
		e = p.Stop()
		select {
		case <-p.Done:
		case <-time.After(5 * time.Second):
			e = errors.New("core termination timeout")
		}
	}
	if e != nil {
		n.mu.Lock()
		n.process = p
		n.state.ObservedState = "StopFailed"
		n.state.LastError = "无法确认核心已经停止，请再次断开"
		n.advanceLocked("state")
		n.mu.Unlock()
		n.log("error", "停止未完成，保留进程监督记录")
		return e
	}
	_ = os.Remove(n.path())
	n.mu.Lock()
	if clear {
		n.state.ObservedState = "Stopped"
		n.state.ConfigPending = false
		n.appliedConfig = [sha256.Size]byte{}
		n.profile = domain.Profile{}
	}
	n.rpc, n.instance, n.assigned = "", "", ""
	n.retiring = nil
	n.state.LastError = ""
	n.advanceLocked("state")
	n.mu.Unlock()
	n.log("info", "核心已停止")
	return e
}

func (n *networkRuntime) watch(proc *coreadapter.Process, run context.Context) {
	defer n.wg.Done()
	select {
	case <-run.Done():
		return
	case <-proc.Done:
	}
	n.mu.Lock()
	if n.process != proc || run.Err() != nil || n.state.DesiredState != "Running" {
		n.mu.Unlock()
		return
	}
	n.process = nil
	n.rpc = ""
	_ = os.Remove(n.path())
	n.failures++
	tries := n.failures
	n.clearSampleLocked()
	if tries > 3 {
		n.state.ObservedState = "Failed"
		n.state.LastError = "核心连续退出，自动恢复已停止"
		n.advanceLocked("state")
		n.mu.Unlock()
		return
	}
	n.state.ObservedState = "Backoff"
	n.advanceLocked("state")
	n.mu.Unlock()
	n.log("warning", "核心意外退出，准备有限重试")
	select {
	case <-run.Done():
		return
	case <-time.After(time.Duration(1<<tries) * time.Second):
	}
	n.lifeMu.Lock()
	defer n.lifeMu.Unlock()
	n.mu.Lock()
	resume := !n.closed && n.state.DesiredState == "Running" && n.run == run && run.Err() == nil && n.state.ObservedState == "Backoff"
	if resume {
		n.state.ObservedState = "Starting"
	}
	n.mu.Unlock()
	if resume {
		_ = n.start(run)
	}
}
