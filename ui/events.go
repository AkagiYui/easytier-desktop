package desktop

import (
	"context"
	"time"
)

// eventNotice carries only ordering metadata; authoritative state comes with its batch.
type eventNotice struct {
	Sequence uint64 `json:"sequence"`
	Kind     string `json:"kind"`
	Time     string `json:"time"`
}

// eventBatch is the bounded Helper event-subscription response.
type eventBatch struct {
	Epoch    string        `json:"epoch"`
	Next     uint64        `json:"next_sequence"`
	Events   []eventNotice `json:"events"`
	Resync   bool          `json:"resync_required"`
	Snapshot *Snapshot     `json:"snapshot,omitempty"`
}

// eventCursor belongs to a single background subscriber, never to persisted GUI preferences.
type eventCursor struct {
	epoch string
	after uint64
}

// accept requires a full snapshot after restart or loss and rejects gaps or backwards cursors.
func (c *eventCursor) accept(b eventBatch) bool {
	if b.Epoch == "" {
		return false
	}
	full := b.Snapshot != nil && b.Snapshot.EventEpoch == b.Epoch && b.Snapshot.Sequence == b.Next
	if c.epoch != b.Epoch || b.Resync {
		if !full {
			return false
		}
		c.epoch = b.Epoch
		c.after = b.Next
		return true
	}
	if b.Next < c.after {
		return false
	}
	next := c.after
	for _, event := range b.Events {
		if event.Sequence != next+1 {
			return false
		}
		next = event.Sequence
	}
	if next != b.Next {
		return false
	}
	if len(b.Events) > 0 && !full {
		return false
	}
	c.after = b.Next
	return true
}

// poll follows bounded events and rereads full state after loss, reconnect or an unknown response.
func (a *App) poll() {
	cursor := eventCursor{}
	a.refresh()
	for a.ctx.Err() == nil {
		ctx, cancel := context.WithTimeout(a.ctx, 7*time.Second)
		var batch eventBatch
		err := a.client.Call(ctx, "WatchEvents", map[string]any{"epoch": cursor.epoch, "after_sequence": cursor.after, "wait_ms": 5000}, &batch)
		cancel()
		if a.ctx.Err() != nil {
			return
		}
		if err != nil || !cursor.accept(batch) {
			cursor = eventCursor{}
			a.refresh()
			timer := time.NewTimer(2 * time.Second)
			select {
			case <-a.ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			continue
		}
		// Re-read the full snapshot after validating the notification. This also
		// handles a Helper restart between event delivery and the follow-up query.
		a.refresh()
	}
}
