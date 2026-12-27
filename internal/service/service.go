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
	"maps"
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
	"easytier.desktop/internal/version"
)

var errStopPersistence = errors.New("stop intent persistence failed")

const SecurityWarning = "Core RPC 无本地身份认证；生产连接已阻断，尚未完成操作系统级隔离。"

// Options are provided only by the fixed service entrypoint, never over IPC.
type Options struct {
	StateDir, BinaryDir string
	NoTUN, Trusted      bool
	// Portable profiles outlive the disposable runtime state.
	Profiles *configstore.Store
}

// Service is independent of GUI lifetime and serializes control requests while each network runs independently.
type Service struct {
	mu, requestMu sync.Mutex
	opts          Options
	store         *configstore.Store
	adapter       *coreadapter.Adapter
	adapterErr    error
	snap          domain.Snapshot
	operations    map[string]domain.Operation
	requests      map[string]cached
	order         []string
	networks      map[string]*networkRuntime
	cancel        context.CancelFunc
	ctx           context.Context
	unlock        func()
	closed        bool
	wg            sync.WaitGroup
	journal       *diagnostics.Journal
	changed       chan struct{}
	events        []domain.Event
	watchers      chan struct{}
	presence      map[string]time.Time
	sampleWake    chan struct{}
}
type cached struct {
	Hash     string          `json:"hash"`
	Response json.RawMessage `json:"response"`
}
type desired struct {
	Networks map[string]bool `json:"networks"`
	BootID   string          `json:"boot_id"`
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
	s := &Service{networks: make(map[string]*networkRuntime), opts: opts, store: store, operations: map[string]domain.Operation{}, requests: map[string]cached{}, unlock: unlock, ctx: ctx, cancel: cancel, changed: make(chan struct{}), watchers: make(chan struct{}, 8), presence: map[string]time.Time{}, sampleWake: make(chan struct{}, 1), snap: domain.Snapshot{Operations: map[string]domain.Operation{}, EventEpoch: configstore.NewID(), SamplingIntervalSeconds: 10, Logs: []domain.Log{}}}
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
	latest := map[string]time.Time{}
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
		if op.Status == "Running" {
			op.Status = "Interrupted"
			op.Error = "HELPER_RESTARTED"
			op.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
			s.operations[id] = op
			recovered = true
		}
		if op.ProfileID != "" && (started.After(latest[op.ProfileID]) || started.Equal(latest[op.ProfileID]) && id > s.snap.Operations[op.ProfileID].ID) {
			latest[op.ProfileID] = started
			s.snap.Operations[op.ProfileID] = op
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
	for id := range s.snap.Operations {
		if _, _, err := s.store.Get(id); err != nil {
			delete(s.snap.Operations, id)
		}
	}
	s.restore()
	s.wg.Add(1)
	go s.sampleLoop()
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
	s.cancel()
	for _, n := range s.networks {
		n.state.DesiredState = "Stopped"
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			n.lifeMu.Lock()
			defer n.lifeMu.Unlock()
			_ = n.stop(true)
		}()
	}
	s.mu.Unlock()
	s.requestMu.Unlock()
	s.wg.Wait()
	var e error
	for _, n := range s.networks {
		if n.process != nil {
			e = errors.New("failed to stop all supervised networks")
		}
	}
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
	hash := sha256.Sum256(append([]byte("v2\x00"+r.Method+"\x00"), r.Params...))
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

func (s *Service) savedProfile(p domain.Profile) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	pending := false
	if n := s.networks[p.ID]; n != nil && n.state.ObservedState == "Running" {
		n.checkConfigLocked()
		pending = n.state.ConfigPending
	}
	return map[string]any{"profile": p, "config_pending": pending}
}

func (s *Service) handle(ctx context.Context, r protocol.Request) protocol.Response {
	ok := func(v any) protocol.Response { return protocol.Response{ID: r.ID, Result: v} }
	bad := func() protocol.Response { return failure(r.ID, "INVALID_REQUEST", "请求参数无效") }
	switch r.Method {
	case "Hello":
		capabilities := []string{"profiles", "multi_network", "operations", "diagnostics", "event_subscription", "presence_sampling", "persistent_logs"}
		if s.opts.Trusted && s.opts.Profiles != nil {
			capabilities = append(capabilities, "export_toml")
		} else {
			capabilities = append(capabilities, "no_secret_readback")
		}
		return ok(map[string]any{"product_version": version.Desktop, "core_version": version.Core, "protocol_major": protocol.Major, "protocol_minor": protocol.Minor, "capabilities": capabilities, "security_warning": s.securityWarning(), "rpc_authenticated": s.adapter != nil && s.adapter.SecureRPC(), "production_ready": s.tunReady(), "test_no_tun": s.opts.NoTUN, "core_available": s.adapterErr == nil})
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
		if !version.Portable && !p.Profile.Features.Empty() {
			return failure(r.ID, "UNSUPPORTED", "网络服务设置需要便携版")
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
		s.log("info", "网络配置已保存")
		return ok(s.savedProfile(v))
	case "DeleteProfile":
		var p target
		if decode(r.Params, &p) != nil {
			return bad()
		}
		s.mu.Lock()
		n := s.networks[p.ID]
		active := n != nil && n.busyLocked()
		s.mu.Unlock()
		if active {
			return failure(r.ID, "BUSY", "请先停止正在运行的网络")
		}
		if e := s.store.Delete(p.ID, p.Revision); e != nil {
			return errResponse(r.ID, e)
		}
		s.mu.Lock()
		delete(s.networks, p.ID)
		delete(s.snap.Operations, p.ID)
		s.mu.Unlock()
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
		if !version.Portable && !profile.Features.Empty() {
			return failure(r.ID, "UNSUPPORTED", "网络服务设置需要便携版")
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
		return ok(s.savedProfile(v))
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
		return s.startNetwork(r, profile)
	case "StopNetwork":
		var p struct {
			ID string `json:"profile_id"`
		}
		if decode(r.Params, &p) != nil || !configstore.ValidID(p.ID) {
			return bad()
		}
		if _, _, e := s.store.Get(p.ID); e != nil {
			return errResponse(r.ID, e)
		}
		return s.stopNetwork(r, p.ID)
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
		n := s.networks[param.ID]
		ready := s.opts.Profiles != nil && n != nil && n.process != nil && n.state.ObservedState == "Running" && n.profile.Revision == param.Revision
		var rpc, instance string
		if ready {
			rpc, instance = n.rpc, n.instance
		}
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
		return ok(map[string]any{"product_version": version.Desktop, "core_version": version.Core, "security_warning": s.securityWarning(), "rpc_authenticated": s.adapter != nil && s.adapter.SecureRPC(), "snapshot": s.Snapshot(), "profiles_count": len(s.store.List()), "secrets_included": false})
	default:
		return failure(r.ID, "UNKNOWN_METHOD", "此版本不支持该操作")
	}
}

type target struct {
	ID       string `json:"profile_id"`
	Revision uint64 `json:"expected_revision"`
}

func (s *Service) beginLocked(method, profileID string) string {
	id := configstore.NewID()
	if len(s.operations) >= 128 {
		for k, v := range s.operations {
			if v.Status != "Running" && s.snap.Operations[v.ProfileID].ID != k {
				delete(s.operations, k)
				break
			}
		}
	}
	s.operations[id] = domain.Operation{ProfileID: profileID, ID: id, Method: method, Status: "Running", StartedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	s.snap.Operations[profileID] = s.operations[id]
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
	if s.snap.Operations[op.ProfileID].ID == id {
		s.snap.Operations[op.ProfileID] = op
	}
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
	v.Operations = maps.Clone(s.snap.Operations)
	v.Networks = make(map[string]domain.NetworkState, len(s.networks))
	for id, n := range s.networks {
		state := n.state
		state.PeersTotal = len(state.Peers)
		state.PeersTruncated = state.PeersTotal > 256
		state.Peers = append([]domain.Peer{}, state.Peers[:min(len(state.Peers), 256)]...)
		v.Networks[id] = state
	}
	v.Logs = append([]domain.Log{}, v.Logs...)
	if len(v.Logs) > 128 {
		v.Logs = v.Logs[len(v.Logs)-128:]
		v.LogsTruncated = true
	}
	// Share the transport budget across networks, retaining their totals and states.
	for {
		b, _ := json.Marshal(v)
		if len(b) <= 200<<10 {
			break
		}
		if len(v.Logs) > 0 {
			v.Logs = v.Logs[len(v.Logs)/2+1:]
			v.LogsTruncated = true
			continue
		}
		reduced := false
		for id, state := range v.Networks {
			if len(state.Peers) > 0 {
				state.Peers = state.Peers[:len(state.Peers)/2]
				state.PeersTruncated = true
				v.Networks[id] = state
				reduced = true
			}
		}
		if !reduced {
			break
		}
	}
	return v
}
func (s *Service) log(level, message string) { s.logFor("", level, message) }
func (s *Service) logFor(profileID, level, message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := domain.Log{ProfileID: profileID, Time: time.Now().UTC().Format(time.RFC3339Nano), Level: level, Message: message}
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
