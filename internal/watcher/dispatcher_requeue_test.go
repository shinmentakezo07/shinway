package watcher

import (
	"context"
	"testing"
)

func TestAckPendingBatchKeepsRequeuedUpdate(t *testing.T) {
	w := &Watcher{authQueue: make(chan AuthUpdate, 4)}
	w.dispatchAuthUpdates([]AuthUpdate{{Action: AuthUpdateActionAdd, ID: "auth-1"}})

	_, keys, seqs, ok := w.nextPendingBatch(context.Background())
	if !ok || len(keys) != 1 {
		t.Fatalf("initial batch missing: ok=%v keys=%v", ok, keys)
	}

	w.dispatchAuthUpdates([]AuthUpdate{{Action: AuthUpdateActionModify, ID: "auth-1"}})
	w.ackPendingBatch(keys, seqs)

	batch, _, _, ok := w.nextPendingBatch(context.Background())
	if !ok || len(batch) != 1 {
		t.Fatalf("re-queued update was dropped: ok=%v batch=%v", ok, batch)
	}
	if batch[0].Action != AuthUpdateActionModify {
		t.Fatalf("re-queued action = %q, want %q", batch[0].Action, AuthUpdateActionModify)
	}
}
