// Package service implements the sole authority for profiles and Core lifecycle.
package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"easytier.desktop/internal/configstore"
	"easytier.desktop/internal/coreadapter"
	"easytier.desktop/internal/diagnostics"
	"easytier.desktop/internal/domain"
	"easytier.desktop/internal/platform"
	"easytier.desktop/internal/protocol"
	"easytier.desktop/internal/supervisor"
)

var errStopPersistence = errors.New("stop intent persistence failed")

const ProductVersion = "0.1.0"
const SecurityWarning = "Core RPC 无本地身份认证；生产连接已阻断，尚未完成操作系统级隔离。"

// Options are provided only by the fixed service entrypoint, never over IPC.
type Options struct {
	StateDir, BinaryDir string
	NoTUN, Trusted      bool
	// Portable profiles outlive the disposable runtime state.
	Profiles *configstore.Store
}

// Service is independent of GUI lifetime and serializes all process mutations.
type Service struct {
	mu, requestMu, lifeMu sync.Mutex
	opts                  Options
	store                 *configstore.Store
	adapter               *coreadapter.Adapter
	adapterErr            error
	snap                  domain.Snapshot
	operations            map[string]domain.Operation
	requests              map[string]cached
	order                 []string
	process               *coreadapter.Process
	rpc, instance         string
	activeRevision        uint64
	cancel                context.CancelFunc
	ctx                   context.Context
	unlock                func()
	closed                bool
	failures              int
	wg                    sync.WaitGroup
	journal               *diagnostics.Journal
	changed               chan struct{}
	events                []domain.Event
	watchers              chan struct{}
	presence              map[string]time.Time
	sampleWake            chan struct{}
}
type cached struct {
	Hash     string          `json:"hash"`
	Response json.RawMessage `json:"response"`
}
type desired struct {
	ProfileID string `json:"profile_id"`
	State     string `json:"state"`
	BootID    string `json:"boot_id"`
}

// New opens protected state, acquires the exclusive helper lock and starts background sampling.
func New(opts Options) (*Service, error) {
	store, e := configstore.New(opts.StateDir)
	if e != nil {
		return nil, e
	}
	if opts.Profiles != nil {
		store = opts.Profiles
	}
	if opts.Trusted {
		if e := coreadapter.VerifyTrustedPath(opts.StateDir); e != nil {
			return nil, e
		}
	}
	unlock, e := supervisor.AcquireLock(filepath.Join(opts.StateDir, "helper.lock"))
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{opts: opts, store: store, operations: map[string]domain.Operation{}, requests: map[string]cached{}, unlock: unlock, ctx: ctx, cancel: cancel, changed: make(chan struct{}), watchers: make(chan struct{}, 8), presence: map[string]time.Time{}, sampleWake: make(chan struct{}, 1), snap: domain.Snapshot{EventEpoch: configstore.NewID(), SamplingIntervalSeconds: 10, DesiredState: "Stopped", ObservedState: "Stopped", Peers: []domain.Peer{}, Logs: []domain.Log{}}}
	s.journal, s.snap.Logs, e = diagnostics.OpenJournal(filepath.Join(opts.StateDir, "logs"), 256<<10, 3)
	if e != nil {
		s.snap.LogPersistenceError = "日志持久化不可用，当前仅保留内存日志"
		s.snap.Logs = []domain.Log{}
	}
	s.adapter, s.adapterErr = coreadapter.New(opts.BinaryDir, opts.Trusted, opts.NoTUN)
	if s.tunReady() {
		s.adapterErr = s.verifyLocalRPC()
		if s.adapterErr != nil {
			s.log("error", "Core 和 CLI 本地认证自检失败")
		}
	}
	s.log("info", "Helper 已启动，等待操作")
	if e = readPrivateJSON(filepath.Join(opts.StateDir, "requests.json"), 2<<20, &s.requests); e != nil || s.requests == nil || len(s.requests) > 256 {
		s.cancel()
		if s.journal != nil {
			_ = s.journal.Close()
		}
		s.unlock()
		return nil, errors.New("idempotency ledger invalid")
	}
	for id := range s.requests {
		s.order = append(s.order, id)
	}
	if e = readPrivateJSON(filepath.Join(opts.StateDir, "operations.json"), 1<<20, &s.operations); e != nil || s.operations == nil || len(s.operations) > 128 {
		s.cancel()
		if s.journal != nil {
			_ = s.journal.Close()
		}
		s.unlock()
		return nil, errors.New("operation journal invalid")
	}
	var latest time.Time
	recovered := false
	for id, op := range s.operations {
		started, e := time.Parse(time.RFC3339Nano, op.StartedAt)
		if e != nil || !configstore.ValidID(id) || op.ID != id {
			s.cancel()
			if s.journal != nil {
				_ = s.journal.Close()
			}
			s.unlock()
			return nil, errors.New("operation journal entry invalid")
		}
		if started.After(latest) || (started.Equal(latest) && id > s.snap.OperationID) {
			latest = started
			s.snap.OperationID = id
		}
		if op.Status == "Running" {
			op.Status = "Interrupted"
			op.Error = "HELPER_RESTARTED"
			op.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
			s.operations[id] = op
			recovered = true
		}
	}
	if recovered {
		b, _ := json.Marshal(s.operations)
		if e = configstore.AtomicWrite(filepath.Join(opts.StateDir, "operations.json"), b); e != nil {
			s.cancel()
			if s.journal != nil {
				_ = s.journal.Close()
			}
			s.unlock()
			return nil, errors.New("operation recovery journal not writable")
		}
	}
	s.wg.Add(1)
	go s.sampleLoop()
	var d desired
	recoveryValid := true
	var saved *desired
	if b, e := os.ReadFile(filepath.Join(opts.StateDir, "desired.json")); e == nil {
		if len(b) > 4096 || json.Unmarshal(b, &d) != nil || (d.State != "Running" && d.State != "Stopped") {
			recoveryValid = false
		} else {
			saved = &d
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		recoveryValid = false
	}
	restore := ""
	if recoveryValid {
		restore = recoveryTarget(store.List(), saved, bootID())
	} else {
		s.log("error", "恢复记录不可读，已禁止自动启动")
	}
	if restore != "" && s.startAllowed() && s.adapterErr == nil {
		if p, _, e := store.Get(restore); e == nil {
			s.mu.Lock()
			s.snap.DesiredState = "Running"
			s.snap.ObservedState = "Starting"
			s.snap.ActiveProfileID = p.ID
			s.mu.Unlock()
			s.wg.Add(1)
			go func() { defer s.wg.Done(); s.lifeMu.Lock(); defer s.lifeMu.Unlock(); _ = s.start(p.ID) }()
		}
	}
	return s, nil
}

// Close stops the complete child tree and leaves no automatic restart task alive.
func (s *Service) Close() error {
	s.requestMu.Lock()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		s.requestMu.Unlock()
		return nil
	}
	s.closed = true
	s.snap.DesiredState = "Stopped"
	s.mu.Unlock()
	s.cancel()
	s.requestMu.Unlock()
	s.lifeMu.Lock()
	e := s.stop(false)
	s.lifeMu.Unlock()
	s.wg.Wait()
	if s.journal != nil {
		if je := s.journal.Close(); e == nil {
			e = je
		}
	}
	s.unlock()
	return e
}
func bootID() string { return platform.BootIdentity() }
func decode(raw json.RawMessage, out any) error {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(out) != nil {
		return errors.New("invalid parameters")
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return errors.New("invalid parameters")
	}
	return nil
}
func failure(id, code, message string) protocol.Response {
	return protocol.Response{ID: id, Error: &protocol.Error{Code: code, Message: message}}
}
func errResponse(id string, e error) protocol.Response {
	code := "INTERNAL"
	message := "操作未完成"
	switch {
	case errors.Is(e, configstore.ErrStorage):
		code = "STORAGE_ERROR"
		message = "无法写入加密配置，修改未保存"
	case errors.Is(e, configstore.ErrConflict):
		code = "CONFLICT"
		message = "配置已被修改，请重新读取"
	case errors.Is(e, configstore.ErrNotFound):
		code = "NOT_FOUND"
		message = "配置不存在"
	case errors.Is(e, configstore.ErrDERP):
		code = "DERP_IDENTITY"
		message = "请检查安全模式、网络名称和密钥强度"
	case errors.Is(e, configstore.ErrInvalid):
		code = "CONFIG_INVALID"
		message = "配置字段无效或超出允许范围"
	}
	return failure(id, code, message)
}
func isMutation(method string) bool {
	switch method {
	case "SaveProfile", "DeleteProfile", "StartNetwork", "StopNetwork", "RestartNetwork", "SetAutoconnect":
		return true
	}
	return false
}

// Handle serves only typed allowlisted methods after transport-level peer authorization.
func (s *Service) Handle(ctx context.Context, r protocol.Request) protocol.Response {
	if r.Method == "WatchEvents" {
		return s.watchEvents(ctx, r)
	}
	s.requestMu.Lock()
	defer s.requestMu.Unlock()
	if r.Major != protocol.Major {
		return failure(r.ID, "VERSION_MISMATCH", "请更新完整客户端与服务")
	}
	limit := 64 << 10
	// Import sends escaped TOML and, on save, the reviewed profile as well.
	// Import itself still enforces the 64 KiB document limit.
	if r.Method == "ImportPreview" || r.Method == "SaveProfile" {
		limit = protocol.MaxMessage - 1024
	}
	if len(r.ID) == 0 || len(r.ID) > 128 || len(r.Params) > limit {
		return failure(r.ID, "INVALID_REQUEST", "请求无效")
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return failure(r.ID, "UNAVAILABLE", "服务正在停止")
	}
	hash := sha256.Sum256(append([]byte(r.Method+"\x00"), r.Params...))
	key := hex.EncodeToString(hash[:])
	if c, ok := s.requests[r.ID]; ok {
		if c.Hash != key {
			return failure(r.ID, "IDEMPOTENCY_CONFLICT", "请求编号已用于其他操作")
		}
		var prior protocol.Response
		if json.Unmarshal(c.Response, &prior) == nil {
			return prior
		}
	}
	if isMutation(r.Method) {
		// A durable pending result makes replays at-most-once even if Helper crashes during commit.
		pending, _ := json.Marshal(failure(r.ID, "OPERATION_UNCERTAIN", "请求已登记；若服务中断，请读取状态后再决定下一步"))
		s.requests[r.ID] = cached{Hash: key, Response: pending}
		s.order = append(s.order, r.ID)
		for len(s.order) > 256 {
			delete(s.requests, s.order[0])
			s.order = s.order[1:]
		}
		s.trimLedger()
		ledger, _ := json.Marshal(s.requests)
		if configstore.AtomicWrite(filepath.Join(s.opts.StateDir, "requests.json"), ledger) != nil {
			delete(s.requests, r.ID)
			return failure(r.ID, "STORAGE_ERROR", "无法持久化请求，尚未执行操作")
		}
	}
	res := s.handle(ctx, r)
	if res.Error == nil && (r.Method == "SaveProfile" || r.Method == "DeleteProfile" || r.Method == "SetAutoconnect") {
		s.mu.Lock()
		s.advanceLocked("profiles")
		s.mu.Unlock()
	}
	if isMutation(r.Method) {
		b, _ := json.Marshal(res)
		_ = json.Unmarshal(b, &res) // Normalize public JSON so first response and persisted replay have identical shapes.
		s.requests[r.ID] = cached{Hash: key, Response: b}

		s.trimLedger()
		b, _ = json.Marshal(s.requests)
		if e := configstore.AtomicWrite(filepath.Join(s.opts.StateDir, "requests.json"), b); e != nil {
			s.log("error", "请求记录写入失败；请读取状态确认操作结果")
		}
	}
	return res
}
func (s *Service) handle(ctx context.Context, r protocol.Request) protocol.Response {
	ok := func(v any) protocol.Response { return protocol.Response{ID: r.ID, Result: v} }
	bad := func() protocol.Response { return failure(r.ID, "INVALID_REQUEST", "请求参数无效") }
	switch r.Method {
	case "Hello":
		capabilities := []string{"profiles", "single_instance", "operations", "diagnostics", "event_subscription", "presence_sampling", "persistent_logs"}
		if s.opts.Trusted && s.opts.Profiles != nil {
			capabilities = append(capabilities, "export_toml")
		} else {
			capabilities = append(capabilities, "no_secret_readback")
		}
		return ok(map[string]any{"product_version": ProductVersion, "core_version": coreadapter.Version, "protocol_major": protocol.Major, "protocol_minor": protocol.Minor, "capabilities": capabilities, "security_warning": s.securityWarning(), "rpc_authenticated": s.adapter != nil && s.adapter.SecureRPC(), "production_ready": s.tunReady(), "test_no_tun": s.opts.NoTUN, "core_available": s.adapterErr == nil})
	case "SetPresence":
		return s.setPresence(r)
	case "Snapshot":
		return ok(s.Snapshot())
	case "ListProfiles":
		return ok(map[string]any{"profiles": s.store.List()})
	case "SaveProfile":
		var p struct {
			Profile  domain.Profile    `json:"profile"`
			Secret   string            `json:"secret"`
			Revision uint64            `json:"expected_revision"`
			Import   string            `json:"import_toml"`
			Groups   map[string]string `json:"group_secrets"`
		}
		if decode(r.Params, &p) != nil {
			return bad()
		}
		if coreadapter.Version != "2.7.2" && !p.Profile.Features.Empty() {
			return failure(r.ID, "UNSUPPORTED", "网络服务设置需要 2.7.2 便携版")
		}
		var keys configstore.FeatureKeys
		if len(r.Params) > 64<<10 && p.Import == "" {
			return bad()
		}
		if p.Import != "" {
			_, secret, e := configstore.Import(p.Import)
			if e != nil {
				return errResponse(r.ID, e)
			}
			keys, e = configstore.ImportKeys(p.Import)
			if e != nil {
				return bad()
			}
			if p.Secret == "" {
				p.Secret = secret
			}
		}
		if keys.Groups == nil {
			keys.Groups = map[string]string{}
		}
		for name, value := range p.Groups {
			if value != "" {
				keys.Groups[name] = value
			}
		}
		v, e := s.store.SaveWithKeys(p.Profile, p.Secret, p.Revision, keys)
		if e != nil {
			return errResponse(r.ID, e)
		}
		s.log("info", "网络配置已保存；运行中的实例需重新启动后应用")
		return ok(map[string]any{"profile": v})
	case "DeleteProfile":
		var p target
		if decode(r.Params, &p) != nil {
			return bad()
		}
		s.mu.Lock()
		active := s.snap.ActiveProfileID == p.ID && s.snap.ObservedState != "Stopped"
		s.mu.Unlock()
		if active {
			return failure(r.ID, "BUSY", "请先停止正在运行的网络")
		}
		if e := s.store.Delete(p.ID, p.Revision); e != nil {
			return errResponse(r.ID, e)
		}
		return ok(map[string]any{"deleted": true})
	case "ExportTOML":
		// Shared system services must never expose the machine's saved secrets.
		// Only the GUI paired to this user's ephemeral helper may request a backup.
		if !s.opts.Trusted || s.opts.Profiles == nil {
			return failure(r.ID, "UNSUPPORTED", "此服务不允许导出密钥")
		}
		var param struct {
			target
			IncludeSecrets bool `json:"include_secrets"`
		}
		if decode(r.Params, &param) != nil || !param.IncludeSecrets || !configstore.ValidID(param.ID) || param.Revision == 0 {
			return bad()
		}
		data, err := s.store.ExportTOML(param.ID, param.Revision)
		if err != nil {
			return errResponse(r.ID, err)
		}
		if len(data) > 64<<10 {
			return failure(r.ID, "EXPORT_TOO_LARGE", "配置超过 TOML 导入大小限制")
		}
		return ok(map[string][]byte{"toml": data})
	case "ImportPreview":
		var p struct {
			TOML string `json:"toml"`
		}
		if decode(r.Params, &p) != nil {
			return bad()
		}
		profile, _, e := configstore.Import(p.TOML)
		if e != nil {
			return errResponse(r.ID, e)
		}
		if coreadapter.Version != "2.7.2" && !profile.Features.Empty() {
			return failure(r.ID, "UNSUPPORTED", "网络服务设置需要 2.7.2 便携版")
		}
		return ok(map[string]any{"profile": profile, "warnings": []string{"预览不会连接网络，密钥留空时沿用导入的密钥。"}})
	case "SetAutoconnect":
		var p struct {
			ID       string `json:"profile_id"`
			Enabled  bool   `json:"enabled"`
			Revision uint64 `json:"expected_revision"`
		}
		if decode(r.Params, &p) != nil {
			return bad()
		}
		v, e := s.store.SetAutoconnect(p.ID, p.Enabled, p.Revision)
		if e != nil {
			return errResponse(r.ID, e)
		}
		return ok(map[string]any{"profile": v})
	case "StartNetwork", "RestartNetwork":
		var p target
		if decode(r.Params, &p) != nil {
			return bad()
		}
		profile, _, e := s.store.Get(p.ID)
		if e != nil {
			return errResponse(r.ID, e)
		}
		if profile.Revision != p.Revision {
			return errResponse(r.ID, configstore.ErrConflict)
		}
		if s.tunReady() && !profile.DHCP && profile.IPv4 == "" {
			return failure(r.ID, "CONFIG_INVALID", "请启用自动分配或设置 IPv4 地址")
		}
		if !s.startAllowed() {
			return failure(r.ID, "SECURITY_BLOCKED", s.securityWarning())
		}
		if s.adapterErr != nil {
			return failure(r.ID, "CORE_UNAVAILABLE", "随包核心未通过完整性校验")
		}
		s.mu.Lock()
		active := s.snap.ActiveProfileID
		state := s.snap.ObservedState
		if state == "Failed" && s.process != nil {
			s.mu.Unlock()
			return failure(r.ID, "BUSY", "仍有受监督核心，请先完成停止")
		}
		if (state != "Stopped" && state != "Failed") && active != p.ID {
			s.mu.Unlock()
			return failure(r.ID, "BUSY", "同一时间只允许一个活动网络")
		}
		if state == "Starting" || state == "Stopping" || state == "Backoff" {
			s.mu.Unlock()
			return failure(r.ID, "BUSY", "已有操作进行中")
		}
		if state == "Running" && r.Method == "StartNetwork" {
			opID := s.snap.OperationID
			s.mu.Unlock()
			return ok(map[string]any{"operation_id": opID})
		}
		s.snap.DesiredState = "Running"
		s.snap.ObservedState = "Starting"
		s.snap.ActiveProfileID = p.ID
		s.failures = 0
		s.mu.Unlock()
		if e := s.persistDesired("Running", p.ID); e != nil {
			s.fail("持久化期望状态失败")
			return failure(r.ID, "STORAGE_ERROR", "状态无法保存")
		}
		op := s.begin(r.Method)
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.lifeMu.Lock()
			defer s.lifeMu.Unlock()
			var e error
			if r.Method == "RestartNetwork" {
				e = s.stop(false)
			}
			if e == nil {
				e = s.start(p.ID)
			}
			s.finish(op, e)
		}()
		return ok(map[string]any{"operation_id": op})
	case "StopNetwork":
		var empty struct{}
		if decode(r.Params, &empty) != nil {
			return bad()
		}
		s.mu.Lock()
		if s.snap.ObservedState == "Stopping" && s.snap.DesiredState == "Stopped" {
			opID := s.snap.OperationID
			s.mu.Unlock()
			return ok(map[string]any{"operation_id": opID})
		}
		alreadyStopped := s.snap.ObservedState == "Stopped" && s.snap.DesiredState == "Stopped" && s.process == nil
		s.snap.DesiredState = "Stopped"
		if !alreadyStopped {
			s.snap.ObservedState = "Stopping"
		}
		s.mu.Unlock()
		persistErr := s.persistDesired("Stopped", "")
		if alreadyStopped {
			if persistErr != nil {
				return failure(r.ID, "STORAGE_ERROR", "核心已停止，但停止意图未能保存；修复存储后重试")
			}
			return ok(map[string]any{"already_stopped": true, "operation_id": ""})
		}
		op := s.begin(r.Method)
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.lifeMu.Lock()
			defer s.lifeMu.Unlock()
			e := s.stop(true)
			if e == nil && persistErr != nil {
				e = errStopPersistence
				s.mu.Lock()
				s.snap.LastError = "核心已停止，但停止意图无法保存；修复存储前不要重启服务"
				s.mu.Unlock()
				s.log("error", "停止已执行，持久化失败需要处理")
			}
			s.finish(op, e)
		}()
		return ok(map[string]any{"operation_id": op})
	case "GetOperation":
		var p struct {
			ID string `json:"operation_id"`
		}
		if decode(r.Params, &p) != nil {
			return bad()
		}
		s.mu.Lock()
		op, exists := s.operations[p.ID]
		s.mu.Unlock()
		if !exists {
			return failure(r.ID, "NOT_FOUND", "操作记录不存在")
		}
		return ok(op)
	case "ExportPortalClient":
		var param struct {
			ID       string `json:"profile_id"`
			Revision uint64 `json:"expected_revision"`
			Name     string `json:"name"`
		}
		if decode(r.Params, &param) != nil || param.Name == "" {
			return bad()
		}
		s.mu.Lock()
		rpc, instance := s.rpc, s.instance
		ready := s.opts.Profiles != nil && s.process != nil && s.snap.ObservedState == "Running" && s.snap.ActiveProfileID == param.ID && s.activeRevision == param.Revision
		s.mu.Unlock()
		p, _, err := s.store.Get(param.ID)
		if !ready || err != nil || p.Revision != param.Revision || !p.Features.Portal.Enabled {
			return failure(r.ID, "PORTAL_RESTART", "请保存并重新连接当前网络，再导出客户端配置")
		}
		cfg, err := s.adapter.PortalConfig(ctx, rpc, instance, param.Name)
		if err != nil {
			return failure(r.ID, "PORTAL_PENDING", "客户端尚未就绪，请检查门户监听和客户端地址")
		}
		return ok(map[string]string{"config": cfg})
	case "Diagnostics":
		return ok(map[string]any{"product_version": ProductVersion, "core_version": coreadapter.Version, "security_warning": s.securityWarning(), "rpc_authenticated": s.adapter != nil && s.adapter.SecureRPC(), "snapshot": s.Snapshot(), "profiles_count": len(s.store.List()), "secrets_included": false})
	default:
		return failure(r.ID, "UNKNOWN_METHOD", "此版本不支持该操作")
	}
}

type target struct {
	ID       string `json:"profile_id"`
	Revision uint64 `json:"expected_revision"`
}

func (s *Service) persistDesired(state, id string) error {
	b, _ := json.Marshal(desired{ProfileID: id, State: state, BootID: bootID()})
	return configstore.AtomicWrite(filepath.Join(s.opts.StateDir, "desired.json"), b)
}
func (s *Service) begin(method string) string {
	id := configstore.NewID()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.operations) >= 128 {
		for k, v := range s.operations {
			if v.Status != "Running" {
				delete(s.operations, k)
				break
			}
		}
	}
	s.operations[id] = domain.Operation{ID: id, Method: method, Status: "Running", StartedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	s.snap.OperationID = id
	s.advanceLocked("state")
	b, _ := json.Marshal(s.operations)
	_ = configstore.AtomicWrite(filepath.Join(s.opts.StateDir, "operations.json"), b)
	return id
}
func (s *Service) finish(id string, e error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	op := s.operations[id]
	op.Status = "Succeeded"
	if e != nil {
		op.Status = "Failed"
		op.Error = "CORE_UNAVAILABLE"
		if errors.Is(e, errStopPersistence) {
			op.Error = "STORAGE_ERROR"
		}
	}
	op.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	s.operations[id] = op
	b, _ := json.Marshal(s.operations)
	_ = configstore.AtomicWrite(filepath.Join(s.opts.StateDir, "operations.json"), b)
	s.advanceLocked("state")
}

// Snapshot makes a defensive copy so concurrent GUI reads cannot mutate service state.
func (s *Service) Snapshot() domain.Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked()
}
func (s *Service) snapshotLocked() domain.Snapshot {
	v := s.snap
	v.PeersTotal = len(v.Peers)
	v.Peers = append([]domain.Peer{}, v.Peers...)
	v.Logs = append([]domain.Log{}, v.Logs...)
	if len(v.Logs) > 128 {
		v.Logs = v.Logs[len(v.Logs)-128:]
		v.LogsTruncated = true
	}
	if len(v.Peers) > 256 {
		v.Peers = v.Peers[:256]
		v.PeersTruncated = true
	}
	for {
		b, _ := json.Marshal(v)
		if len(b) <= 200<<10 {
			break
		}
		if len(v.Logs) > 0 {
			v.Logs = v.Logs[len(v.Logs)/2+1:]
			v.LogsTruncated = true
		} else if len(v.Peers) > 0 {
			v.Peers = v.Peers[:len(v.Peers)/2]
			v.PeersTruncated = true
		} else {
			break
		}
	}
	return v
}
func (s *Service) log(level, message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := domain.Log{Time: time.Now().UTC().Format(time.RFC3339Nano), Level: level, Message: message}
	s.snap.Logs = append(s.snap.Logs, entry)
	if len(s.snap.Logs) > 256 {
		s.snap.Logs = s.snap.Logs[len(s.snap.Logs)-256:]
	}
	if s.journal != nil {
		if e := s.journal.Append(entry); e != nil {
			s.snap.LogPersistenceError = "日志落盘失败，当前仅保留内存日志"
		}
	}
	s.advanceLocked("log")
}
func (s *Service) clearSampleLocked() {
	s.snap.Node = domain.Node{}
	s.snap.Peers = []domain.Peer{}
	s.snap.Traffic = domain.Traffic{}
	s.snap.SampledAt = ""
}
func (s *Service) fail(message string) {
	s.mu.Lock()
	s.snap.ObservedState = "Failed"
	s.snap.LastError = message
	s.clearSampleLocked()
	s.advanceLocked("state")
	s.mu.Unlock()
	s.log("error", message)
}
func UUID(id string) string {
	return id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
}
func (s *Service) start(id string) error {
	p, secret, e := s.store.Get(id)
	if e != nil {
		s.fail("配置不可用")
		return e
	}
	s.mu.Lock()
	if s.closed || s.snap.DesiredState != "Running" {
		s.mu.Unlock()
		return errors.New("start canceled")
	}
	s.mu.Unlock()
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		s.fail("本地管理端点不可用")
		return e
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	rpc := coreadapter.RPCAddress(port)
	instance := UUID(configstore.NewID())
	keys, e := s.store.Keys(p)
	if e != nil {
		s.fail("配置已更改，请重新连接")
		return e
	}
	b, e := keys.Render(p, secret, instance, rpc, s.opts.NoTUN)
	if e != nil {
		s.fail("配置渲染失败")
		return e
	}
	path := filepath.Join(s.opts.StateDir, "runtime.toml")
	if e = configstore.AtomicWrite(path, b); e != nil {
		s.fail("运行配置写入失败")
		return e
	}
	if e = s.adapter.Validate(s.ctx, path); e != nil {
		s.fail("核心拒绝运行配置")
		return e
	}
	s.mu.Lock()
	if s.closed || s.snap.DesiredState != "Running" {
		s.mu.Unlock()
		return errors.New("start canceled")
	}
	s.mu.Unlock()
	sensitive := []string{keys.Portal}
	for _, value := range keys.Groups {
		sensitive = append(sensitive, value)
	}
	proc, e := s.adapter.Start(context.WithoutCancel(s.ctx), path, rpc, diagnostics.NewWriter(secret, func(message string) { s.log("info", message) }, sensitive...))
	if e != nil {
		s.fail("核心启动失败")
		return e
	}
	s.mu.Lock()
	s.process = proc
	s.rpc = rpc
	s.instance = instance
	s.activeRevision = p.Revision
	s.mu.Unlock()
	deadline := time.Now().Add(12 * time.Second)
	if !s.opts.NoTUN {
		deadline = time.Now().Add(45 * time.Second)
	}
	waitingForTUN := false
	for time.Now().Before(deadline) {
		select {
		case <-proc.Done:
			s.mu.Lock()
			s.process = nil
			s.mu.Unlock()
			s.fail("核心在就绪前退出")
			return errors.New("core exited")
		default:
		}
		node, peers, traffic, e := s.adapter.Query(s.ctx, rpc, instance)
		waitingForTUN = e == nil && !s.opts.NoTUN && !interfaceReady(node.IPv4)
		if e == nil && !waitingForTUN && (p.Hostname == "" || node.Hostname == p.Hostname) {
			s.mu.Lock()
			s.snap.ObservedState = "Running"
			s.snap.LastError = ""
			s.snap.Node = node
			s.snap.Peers = peers
			s.snap.Traffic = traffic
			s.snap.SampledAt = time.Now().UTC().Format(time.RFC3339Nano)
			s.advanceLocked("state")
			s.mu.Unlock()
			s.log("info", "核心已通过管理接口就绪检查")
			s.wg.Add(1)
			go s.watch(proc, id)
			return nil
		}
		select {
		case <-s.ctx.Done():
			_ = proc.Stop()
			return s.ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	_ = s.stop(false)
	if waitingForTUN {
		s.fail("虚拟网卡尚未获得地址，请检查虚拟网卡权限和地址分配设置")
	} else {
		s.fail("核心就绪检查超时")
	}
	return errors.New("readiness timeout")
}
func (s *Service) stop(clear bool) error {
	s.mu.Lock()
	p := s.process
	s.process = nil
	s.clearSampleLocked()
	s.mu.Unlock()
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
		s.mu.Lock()
		s.process = p
		s.snap.ObservedState = "Failed"
		s.snap.LastError = "无法确认核心已经停止"
		s.advanceLocked("state")
		s.mu.Unlock()
		s.log("error", "停止未完成，保留进程监督记录")
		return e
	}
	_ = os.Remove(filepath.Join(s.opts.StateDir, "runtime.toml"))
	s.mu.Lock()
	if clear {
		s.snap.ActiveProfileID = ""
	}
	s.snap.ObservedState = "Stopped"
	s.snap.LastError = ""
	s.advanceLocked("state")
	s.mu.Unlock()
	s.log("info", "核心已停止")
	return e
}
func (s *Service) watch(proc *coreadapter.Process, id string) {
	defer s.wg.Done()
	select {
	case <-s.ctx.Done():
		return
	case <-proc.Done:
	}
	s.mu.Lock()
	if s.process != proc || s.closed || s.snap.DesiredState != "Running" {
		s.mu.Unlock()
		return
	}
	s.process = nil
	s.failures++
	tries := s.failures
	s.clearSampleLocked()
	if tries > 3 {
		s.snap.ObservedState = "Failed"
		s.snap.LastError = "核心连续退出，自动恢复已停止"
		s.advanceLocked("state")
		s.mu.Unlock()
		return
	}
	s.snap.ObservedState = "Backoff"
	s.advanceLocked("state")
	s.mu.Unlock()
	s.log("warning", "核心意外退出，准备有限重试")
	select {
	case <-s.ctx.Done():
		return
	case <-time.After(time.Duration(1<<tries) * time.Second):
	}
	s.lifeMu.Lock()
	defer s.lifeMu.Unlock()
	s.mu.Lock()
	resume := !s.closed && s.snap.DesiredState == "Running" && s.snap.ActiveProfileID == id
	if resume {
		s.snap.ObservedState = "Starting"
	}
	s.mu.Unlock()
	if resume {
		_ = s.start(id)
	}
}

// recoveryTarget respects same-boot manual stop even if the profile enables boot autoconnect.
func recoveryTarget(profiles []domain.Profile, saved *desired, currentBoot string) string {
	if currentBoot == "" {
		return ""
	}
	if saved != nil && currentBoot != "" && saved.BootID == currentBoot {
		if saved.State == "Running" {
			for _, p := range profiles {
				if p.ID == saved.ProfileID {
					return p.ID
				}
			}
		}
		return ""
	}
	for _, p := range profiles {
		if p.Autoconnect {
			return p.ID
		}
	}
	return ""
}

// readPrivateJSON checks file type, permissions and size before allocating its contents.
func readPrivateJSON(path string, max int64, out any) error {
	st, e := os.Lstat(path)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return e
	}
	if !st.Mode().IsRegular() || !configstore.PrivatePermissions(path, st) || st.Size() > max {
		return errors.New("unsafe private state")
	}
	b, e := os.ReadFile(path)
	if e != nil {
		return e
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if e = d.Decode(out); e != nil {
		return e
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return errors.New("trailing state data")
	}
	return nil
}

// trimLedger keeps retained responses within the same byte budget enforced on restart.
func (s *Service) trimLedger() {
	for {
		b, _ := json.Marshal(s.requests)
		if len(b) <= 1536<<10 || len(s.order) <= 1 {
			return
		}
		delete(s.requests, s.order[0])
		s.order = s.order[1:]
	}
}

func (s *Service) tunReady() bool {
	return s.opts.Trusted && !s.opts.NoTUN && s.adapterErr == nil && s.adapter != nil && s.adapter.CanUseTUN()
}

func (s *Service) startAllowed() bool {
	return (s.opts.NoTUN && !s.opts.Trusted) || s.tunReady()
}

func (s *Service) securityWarning() string {
	if s.tunReady() {
		return ""
	}
	if s.opts.Trusted && s.adapterErr != nil {
		return "核心文件校验或管理接口自检失败，请使用完整安装包修复。"
	}
	if s.adapter != nil && s.adapter.SecureRPC() {
		return "已启用双向管理接口认证；生产连接仍受发布门槛阻断，签名、TUN及平台实机验收未完成。"
	}
	return SecurityWarning
}
