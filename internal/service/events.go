package service

import (
	"context"
	"easytier.desktop/internal/configstore"
	"easytier.desktop/internal/domain"
	"easytier.desktop/internal/protocol"
	"time"
)

// advanceLocked appends bounded event metadata and wakes subscribers without blocking producers.
func (s *Service) advanceLocked(kind string) {
	s.snap.Sequence++
	s.events = append(s.events, domain.Event{Sequence: s.snap.Sequence, Kind: kind, Time: time.Now().UTC().Format(time.RFC3339Nano)})
	if len(s.events) > 128 {
		s.events = s.events[len(s.events)-128:]
	}
	close(s.changed)
	s.changed = make(chan struct{})
}
func (s *Service) watchEvents(ctx context.Context, r protocol.Request) protocol.Response {
	if r.Major != protocol.Major {
		return failure(r.ID, "VERSION_MISMATCH", "请更新完整客户端与服务")
	}
	if len(r.ID) == 0 || len(r.ID) > 128 || len(r.Params) > 1024 {
		return failure(r.ID, "INVALID_REQUEST", "订阅请求无效")
	}
	var p struct {
		Epoch string `json:"epoch"`
		After uint64 `json:"after_sequence"`
		Wait  int    `json:"wait_ms"`
	}
	if decode(r.Params, &p) != nil || len(p.Epoch) > 64 || p.Wait < 0 || p.Wait > 5000 {
		return failure(r.ID, "INVALID_REQUEST", "订阅参数无效")
	}
	select {
	case s.watchers <- struct{}{}:
		defer func() { <-s.watchers }()
	default:
		return failure(r.ID, "BUSY", "订阅数量已达上限")
	}
	timer := time.NewTimer(time.Duration(p.Wait) * time.Millisecond)
	defer timer.Stop()
	for {
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return failure(r.ID, "UNAVAILABLE", "服务正在停止")
		}
		batch := domain.EventBatch{Epoch: s.snap.EventEpoch, NextSequence: s.snap.Sequence, Events: []domain.Event{}}
		oldest := s.snap.Sequence + 1
		if len(s.events) > 0 {
			oldest = s.events[0].Sequence
		}
		batch.ResyncRequired = p.Epoch != s.snap.EventEpoch || p.After > s.snap.Sequence || (p.After < s.snap.Sequence && p.After+1 < oldest)
		if batch.ResyncRequired || p.After < s.snap.Sequence {
			if !batch.ResyncRequired {
				for _, event := range s.events {
					if event.Sequence > p.After {
						batch.Events = append(batch.Events, event)
					}
				}
			}
			snap := s.snapshotLocked()
			batch.Snapshot = &snap
			s.mu.Unlock()
			return protocol.Response{ID: r.ID, Result: batch}
		}
		changed := s.changed
		s.mu.Unlock()
		if p.Wait == 0 {
			return protocol.Response{ID: r.ID, Result: batch}
		}
		select {
		case <-ctx.Done():
			return failure(r.ID, "OPERATION_TIMEOUT", "订阅已取消")
		case <-s.ctx.Done():
			return failure(r.ID, "UNAVAILABLE", "服务正在停止")
		case <-timer.C:
			return protocol.Response{ID: r.ID, Result: batch}
		case <-changed:
		}
	}
}

// setPresence is a short-lived sampling hint, never an authorization or lifecycle signal.
func (s *Service) setPresence(r protocol.Request) protocol.Response {
	var p struct {
		SessionID  string `json:"session_id"`
		Foreground bool   `json:"foreground"`
	}
	if decode(r.Params, &p) != nil || !configstore.ValidID(p.SessionID) {
		return failure(r.ID, "INVALID_REQUEST", "会话提示无效")
	}
	s.mu.Lock()
	now := time.Now()
	s.expirePresenceLocked(now)
	if p.Foreground {
		if _, ok := s.presence[p.SessionID]; !ok && len(s.presence) >= 32 {
			s.mu.Unlock()
			return failure(r.ID, "BUSY", "会话提示数量已达上限")
		}
		s.presence[p.SessionID] = now.Add(15 * time.Second)
	} else {
		delete(s.presence, p.SessionID)
	}
	interval := s.samplingIntervalLocked(now)
	changedInterval := s.snap.SamplingIntervalSeconds != int(interval/time.Second)
	if changedInterval {
		s.snap.SamplingIntervalSeconds = int(interval / time.Second)
		s.advanceLocked("sampling")
	}
	s.mu.Unlock()
	if changedInterval {
		select {
		case s.sampleWake <- struct{}{}:
		default:
		}
	}
	return protocol.Response{ID: r.ID, Result: map[string]any{"lease_seconds": 15, "sampling_interval_seconds": int(interval / time.Second)}}
}
func (s *Service) expirePresenceLocked(now time.Time) {
	for key, expiry := range s.presence {
		if !expiry.After(now) {
			delete(s.presence, key)
		}
	}
}
func (s *Service) samplingIntervalLocked(now time.Time) time.Duration {
	s.expirePresenceLocked(now)
	if len(s.presence) > 0 {
		return 2 * time.Second
	}
	return 10 * time.Second
}

// sampleLoop dispatches at most one query per network at foreground/background cadence, independent of GUI components.
func (s *Service) sampleLoop() {
	defer s.wg.Done()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.sampleWake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			s.mu.Lock()
			interval := s.samplingIntervalLocked(time.Now())
			s.mu.Unlock()
			timer.Reset(interval)
			continue
		case <-timer.C:
		}
		s.mu.Lock()
		interval := s.samplingIntervalLocked(time.Now())
		if s.snap.SamplingIntervalSeconds != int(interval/time.Second) {
			s.snap.SamplingIntervalSeconds = int(interval / time.Second)
			s.advanceLocked("sampling")
		}
		for _, n := range s.networks {
			if n.sampling || n.process == nil || n.state.ObservedState != "Running" {
				continue
			}
			n.sampling = true
			s.wg.Add(1)
			go n.sample(n.run, n.rpc, n.instance)
		}
		s.mu.Unlock()
		timer.Reset(interval)
	}
}

func (n *networkRuntime) sample(run context.Context, rpc, instance string) {
	defer n.wg.Done()
	node, peers, traffic, err := n.adapter.Query(run, rpc, instance)
	n.mu.Lock()
	defer n.mu.Unlock()
	n.sampling = false
	if run.Err() != nil || n.instance != instance || n.state.ObservedState != "Running" {
		return
	}
	if err != nil {
		n.clearSampleLocked()
		n.state.LastError = "状态采样失败，当前节点数据不可用"
	} else {
		if node.IPv4 != "" && node.IPv4 != n.assigned {
			if reason := n.addressConflictLocked(n.profile, node.IPv4); reason != "" {
				// An address acquired after startup must not displace another network.
				n.state.ObservedState = "Stopping"
				n.state.LastError = reason
				n.clearSampleLocked()
				n.advanceLocked("state")
				n.wg.Add(1)
				go n.rejectAddress(run, reason)
				return
			}
			n.assigned = node.IPv4
		}
		n.state.Node = node
		n.state.Peers = peers
		n.state.Traffic = traffic
		n.state.LastError = ""
		n.state.SampledAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	n.advanceLocked("sample")
}

func (n *networkRuntime) rejectAddress(run context.Context, reason string) {
	defer n.wg.Done()
	n.lifeMu.Lock()
	defer n.lifeMu.Unlock()
	if run.Err() != nil {
		return
	}
	if n.stop(false) == nil {
		n.fail(reason)
	}
}
