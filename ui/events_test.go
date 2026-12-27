package desktop

import "testing"

// TestEventCursorRequiresAuthoritativeRecovery protects against restart, gaps and duplicate ordering.
func TestEventCursorRequiresAuthoritativeRecovery(t *testing.T) {
	c := eventCursor{}
	full := func(epoch string, n uint64) *Snapshot { return &Snapshot{EventEpoch: epoch, Sequence: n} }
	if c.accept(eventBatch{Epoch: "first", Next: 9}) {
		t.Fatal("accepted initial cursor without full snapshot")
	}
	if !c.accept(eventBatch{Epoch: "first", Next: 9, Resync: true, Snapshot: full("first", 9)}) {
		t.Fatal("initial full snapshot rejected")
	}
	if c.accept(eventBatch{Epoch: "first", Next: 11, Events: []eventNotice{{Sequence: 11}}, Snapshot: full("first", 11)}) {
		t.Fatal("accepted missing event 10")
	}
	if !c.accept(eventBatch{Epoch: "first", Next: 11, Events: []eventNotice{{Sequence: 10}, {Sequence: 11}}, Snapshot: full("first", 11)}) {
		t.Fatal("valid contiguous events rejected")
	}
	if c.accept(eventBatch{Epoch: "first", Next: 10}) {
		t.Fatal("accepted backwards sequence")
	}
	if c.accept(eventBatch{Epoch: "restarted", Next: 1, Resync: true}) {
		t.Fatal("accepted service restart without snapshot")
	}
	if !c.accept(eventBatch{Epoch: "restarted", Next: 1, Resync: true, Snapshot: full("restarted", 1)}) {
		t.Fatal("restart snapshot rejected")
	}
	if !c.accept(eventBatch{Epoch: "restarted", Next: 1}) {
		t.Fatal("empty heartbeat rejected")
	}
	if c.accept(eventBatch{Epoch: "restarted", Next: 2, Events: []eventNotice{{Sequence: 2}}, Snapshot: full("wrong-epoch", 2)}) {
		t.Fatal("accepted mismatched snapshot epoch")
	}
}
