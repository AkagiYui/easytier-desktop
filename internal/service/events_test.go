package service

import (
	"context"
	"easytier.desktop/internal/domain"
	"easytier.desktop/internal/protocol"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestEventSubscribeWakeAndLostCursorRecovery(t *testing.T) {
	s := testService(t)
	res := s.Handle(context.Background(), request("first", "WatchEvents", map[string]any{"epoch": "", "after_sequence": 0, "wait_ms": 0}))
	first := res.Result.(domain.EventBatch)
	if !first.ResyncRequired || first.Snapshot == nil || first.Epoch == "" {
		t.Fatal(first)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan protocol.Response, 1)
	go func() {
		done <- s.Handle(ctx, request("wait", "WatchEvents", map[string]any{"epoch": first.Epoch, "after_sequence": first.NextSequence, "wait_ms": 5000}))
	}()
	deadline := time.Now().Add(time.Second)
	for len(s.watchers) == 0 && time.Now().Before(deadline) {
		runtime.Gosched()
	}
	start := time.Now()
	if r := s.Handle(context.Background(), request("hello-during-watch", "Hello", map[string]any{})); r.Error != nil {
		t.Fatal(r.Error)
	}
	if time.Since(start) > time.Second {
		t.Fatal("subscription blocked commands")
	}
	s.log("info", "changed")
	select {
	case r := <-done:
		b := r.Result.(domain.EventBatch)
		if b.ResyncRequired || len(b.Events) != 1 || b.Snapshot == nil {
			t.Fatal(b)
		}
	case <-time.After(time.Second):
		t.Fatal("subscriber did not wake")
	}
	s.mu.Lock()
	for i := 0; i < 140; i++ {
		s.advanceLocked("test")
	}
	s.mu.Unlock()
	res = s.Handle(context.Background(), request("gap", "WatchEvents", map[string]any{"epoch": first.Epoch, "after_sequence": first.NextSequence, "wait_ms": 0}))
	batch := res.Result.(domain.EventBatch)
	if !batch.ResyncRequired || batch.Snapshot == nil {
		t.Fatal("lost cursor not resynchronized")
	}
}
func TestSubscriptionLimitsAndCancellation(t *testing.T) {
	s := testService(t)
	for i := 0; i < 8; i++ {
		s.watchers <- struct{}{}
	}
	res := s.Handle(context.Background(), request("busy", "WatchEvents", map[string]any{}))
	if res.Error == nil || res.Error.Code != "BUSY" {
		t.Fatal(res)
	}
	for i := 0; i < 8; i++ {
		<-s.watchers
	}
	snap := s.Snapshot()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res = s.Handle(ctx, request("cancelled", "WatchEvents", map[string]any{"epoch": snap.EventEpoch, "after_sequence": snap.Sequence, "wait_ms": 5000}))
	if res.Error == nil || res.Error.Code != "OPERATION_TIMEOUT" {
		t.Fatal(res)
	}
}
func TestPresenceLeaseExpiresWithoutStoppingNetwork(t *testing.T) {
	s := testService(t)
	id := strings.Repeat("a", 32)
	res := s.Handle(context.Background(), request("present", "SetPresence", map[string]any{"session_id": id, "foreground": true}))
	if res.Error != nil {
		t.Fatal(res.Error)
	}
	if s.Snapshot().SamplingIntervalSeconds != 2 {
		t.Fatal("foreground cadence missing")
	}
	s.mu.Lock()
	interval := s.samplingIntervalLocked(time.Now().Add(16 * time.Second))
	s.mu.Unlock()
	if interval != 10*time.Second {
		t.Fatal("stale presence did not expire")
	}
	if len(s.Snapshot().Networks) != 0 {
		t.Fatal("presence altered lifecycle")
	}
}
func TestSnapshotIsExplicitlyBounded(t *testing.T) {
	s := testService(t)
	s.mu.Lock()
	n := s.networkLocked("p")
	for i := 0; i < 4096; i++ {
		n.state.Peers = append(n.state.Peers, domain.Peer{ID: fmt.Sprint(i), Hostname: strings.Repeat("<", 256), IPv4: strings.Repeat("x", 256)})
	}
	for i := 0; i < 256; i++ {
		s.snap.Logs = append(s.snap.Logs, domain.Log{Message: strings.Repeat("<", 512)})
	}
	s.mu.Unlock()
	snap := s.Snapshot()
	b, _ := json.Marshal(snap)
	if len(b) > 200<<10 || !snap.Networks["p"].PeersTruncated || !snap.LogsTruncated || snap.Networks["p"].PeersTotal != 4096 {
		t.Fatal("unbounded or silent truncation", len(b), snap.Networks["p"].PeersTotal)
	}
}
func TestManualStopOverridesSameBootAutoconnect(t *testing.T) {
	profiles := []domain.Profile{{ID: "p", Autoconnect: true}, {ID: "q", Autoconnect: true}, {ID: "r"}}
	saved := desired{Networks: map[string]bool{"p": false, "q": true, "r": true}, BootID: "boot-a"}
	if got := recoveryTargets(profiles, saved, "boot-a"); len(got) != 2 || got[0].ID != "q" || got[1].ID != "r" {
		t.Fatal(got)
	}
	if got := recoveryTargets(profiles, saved, "boot-b"); len(got) != 2 || got[0].ID != "p" || got[1].ID != "q" {
		t.Fatal(got)
	}
}
