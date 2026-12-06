// dispatcher.go implements auth update dispatching and queue management.
// It batches, deduplicates, and delivers auth updates to registered consumers.
package watcher

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"time"

	"github.com/shinmentakezo07/shinway/v7/internal/config"
	"github.com/shinmentakezo07/shinway/v7/internal/watcher/synthesizer"
	coreauth "github.com/shinmentakezo07/shinway/v7/sdk/shinway/auth"
)

var snapshotCoreAuthsFunc = snapshotCoreAuths

func (w *Watcher) setAuthUpdateQueue(queue chan<- AuthUpdate) {
	w.clientsMutex.Lock()
	defer w.clientsMutex.Unlock()
	w.authQueue = queue
	if w.dispatchCond == nil {
		w.dispatchCond = sync.NewCond(&w.dispatchMu)
	}
	if w.dispatchCancel != nil {
		w.dispatchCancel()
		if w.dispatchCond != nil {
			w.dispatchMu.Lock()
			w.dispatchCond.Broadcast()
			w.dispatchMu.Unlock()
		}
		w.dispatchCancel = nil
	}
	if queue != nil {
		ctx, cancel := context.WithCancel(context.Background())
		w.dispatchCancel = cancel
		go w.dispatchLoop(ctx)
	}
}

func (w *Watcher) dispatchRuntimeAuthUpdate(update AuthUpdate) bool {
	if w == nil {
		return false
	}
	w.clientsMutex.Lock()
	if w.runtimeAuths == nil {
		w.runtimeAuths = make(map[string]*coreauth.Auth)
	}
	switch update.Action {
	case AuthUpdateActionAdd, AuthUpdateActionModify:
		if update.Auth != nil && update.Auth.ID != "" {
			clone := update.Auth.Clone()
			w.runtimeAuths[clone.ID] = clone
			if w.currentAuths == nil {
				w.currentAuths = make(map[string]*coreauth.Auth)
			}
			w.currentAuths[clone.ID] = clone.Clone()
		}
	case AuthUpdateActionDelete:
		id := update.ID
		if id == "" && update.Auth != nil {
			id = update.Auth.ID
		}
		if id != "" {
			delete(w.runtimeAuths, id)
			if w.currentAuths != nil {
				delete(w.currentAuths, id)
			}
		}
	}
	w.clientsMutex.Unlock()
	if w.getAuthQueue() == nil {
		return false
	}
	w.dispatchAuthUpdates([]AuthUpdate{update})
	return true
}

func (w *Watcher) dispatchPersistedAuthUpdate(update AuthUpdate) bool {
	if w == nil {
		return false
	}
	if update.Auth == nil || update.Auth.ID == "" {
		return false
	}
	path := ""
	if update.Auth.Attributes != nil {
		path = update.Auth.Attributes["path"]
		if path == "" {
			path = update.Auth.Attributes["source"]
		}
	}
	normalized := w.normalizeAuthPath(path)
	if normalized == "" {
		return false
	}
	clone := update.Auth.Clone()
	w.clientsMutex.Lock()
	if w.fileAuthsByPath == nil {
		w.fileAuthsByPath = make(map[string]map[string]*coreauth.Auth)
	}
	pathAuths := w.fileAuthsByPath[normalized]
	if pathAuths == nil {
		pathAuths = make(map[string]*coreauth.Auth)
		w.fileAuthsByPath[normalized] = pathAuths
	}
	pathAuths[clone.ID] = nil
	if w.currentAuths == nil {
		w.currentAuths = make(map[string]*coreauth.Auth)
	}
	w.currentAuths[clone.ID] = clone
	w.clientsMutex.Unlock()
	if w.getAuthQueue() == nil {
		return false
	}
	if update.ID == "" {
		update.ID = clone.ID
	}
	update.Auth = clone.Clone()
	w.dispatchAuthUpdates([]AuthUpdate{update})
	return true
}

func (w *Watcher) refreshAuthState(force bool) {
	w.clientsMutex.RLock()
	cfg := w.config
	authDir := w.authDir
	parser := w.pluginAuthParser
	w.clientsMutex.RUnlock()
	auths := snapshotCoreAuthsFunc(cfg, authDir, parser)
	w.clientsMutex.Lock()
	if len(w.runtimeAuths) > 0 {
		for _, a := range w.runtimeAuths {
			if a != nil {
				auths = append(auths, a.Clone())
			}
		}
	}
	updates := w.prepareAuthUpdatesLocked(auths, force)
	w.clientsMutex.Unlock()
	w.dispatchAuthUpdates(updates)
}

func (w *Watcher) prepareAuthUpdatesLocked(auths []*coreauth.Auth, force bool) []AuthUpdate {
	newState := make(map[string]*coreauth.Auth, len(auths))
	orderedIDs := make([]string, 0, len(auths))
	for _, auth := range auths {
		if auth == nil || auth.ID == "" {
			continue
		}
		if _, exists := newState[auth.ID]; !exists {
			orderedIDs = append(orderedIDs, auth.ID)
		}
		newState[auth.ID] = auth.Clone()
	}
	if w.currentAuths == nil {
		w.currentAuths = newState
		if w.authQueue == nil {
			return nil
		}
		updates := make([]AuthUpdate, 0, len(newState))
		for _, id := range orderedIDs {
			auth := newState[id]
			if auth == nil {
				continue
			}
			updates = append(updates, AuthUpdate{Action: AuthUpdateActionAdd, ID: id, Auth: auth.Clone()})
		}
		return updates
	}
	if w.authQueue == nil {
		w.currentAuths = newState
		return nil
	}
	updates := make([]AuthUpdate, 0, len(newState)+len(w.currentAuths))
	for _, id := range orderedIDs {
		auth := newState[id]
		if auth == nil {
			continue
		}
		if existing, ok := w.currentAuths[id]; !ok {
			updates = append(updates, AuthUpdate{Action: AuthUpdateActionAdd, ID: id, Auth: auth.Clone()})
		} else if force || !authEqual(existing, auth) {
			updates = append(updates, AuthUpdate{Action: AuthUpdateActionModify, ID: id, Auth: auth.Clone()})
		}
	}
	for id := range w.currentAuths {
		if _, ok := newState[id]; !ok {
			updates = append(updates, AuthUpdate{Action: AuthUpdateActionDelete, ID: id})
		}
	}
	w.currentAuths = newState
	return updates
}

func (w *Watcher) dispatchAuthUpdates(updates []AuthUpdate) {
	if len(updates) == 0 {
		return
	}
	queue := w.getAuthQueue()
	if queue == nil {
		return
	}
	baseTS := time.Now().UnixNano()
	w.dispatchMu.Lock()
	if w.pendingUpdates == nil {
		w.pendingUpdates = make(map[string]AuthUpdate)
	}
	if w.pendingSeq == nil {
		w.pendingSeq = make(map[string]uint64)
	}
	for idx, update := range updates {
		key := w.authUpdateKey(update, baseTS+int64(idx))
		if _, exists := w.pendingUpdates[key]; !exists {
			w.pendingOrder = append(w.pendingOrder, key)
		}
		w.pendingUpdates[key] = update
		w.pendingSeqCounter++
		w.pendingSeq[key] = w.pendingSeqCounter
	}
	if w.dispatchCond != nil {
		w.dispatchCond.Signal()
	}
	w.dispatchMu.Unlock()
}

func (w *Watcher) authUpdateKey(update AuthUpdate, ts int64) string {
	if update.ID != "" {
		return update.ID
	}
	return fmt.Sprintf("%s:%d", update.Action, ts)
}

func (w *Watcher) dispatchLoop(ctx context.Context) {
	for {
		batch, keys, seqs, ok := w.nextPendingBatch(ctx)
		if !ok {
			return
		}
		queue := w.getAuthQueue()
		if queue == nil {
			if ctx.Err() != nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
			continue
		}
		if !w.deliverBatch(ctx, queue, batch) {
			return
		}
		// Only drop the queued updates once the consumer accepted them, so a
		// temporarily unavailable queue cannot silently discard auth changes.
		w.ackPendingBatch(keys, seqs)
	}
}

// nextPendingBatch returns the currently pending updates without removing them.
func (w *Watcher) nextPendingBatch(ctx context.Context) ([]AuthUpdate, []string, []uint64, bool) {
	w.dispatchMu.Lock()
	defer w.dispatchMu.Unlock()
	for len(w.pendingOrder) == 0 {
		if ctx.Err() != nil {
			return nil, nil, nil, false
		}
		w.dispatchCond.Wait()
		if ctx.Err() != nil {
			return nil, nil, nil, false
		}
	}
	batch := make([]AuthUpdate, 0, len(w.pendingOrder))
	keys := make([]string, 0, len(w.pendingOrder))
	seqs := make([]uint64, 0, len(w.pendingOrder))
	for _, key := range w.pendingOrder {
		batch = append(batch, w.pendingUpdates[key])
		keys = append(keys, key)
		seqs = append(seqs, w.pendingSeq[key])
	}
	return batch, keys, seqs, true
}

// deliverBatch sends every update to the queue. It reports false when the
// context was cancelled before the batch was fully delivered.
func (w *Watcher) deliverBatch(ctx context.Context, queue chan<- AuthUpdate, batch []AuthUpdate) bool {
	for _, update := range batch {
		select {
		case queue <- update:
		case <-ctx.Done():
			return false
		}
	}
	return true
}

// ackPendingBatch removes the delivered keys, keeping any update that was
// re-queued while the batch was in flight.
func (w *Watcher) ackPendingBatch(keys []string, seqs []uint64) {
	w.dispatchMu.Lock()
	defer w.dispatchMu.Unlock()
	deliveredSeq := make(map[string]uint64, len(keys))
	for index, key := range keys {
		if index < len(seqs) {
			deliveredSeq[key] = seqs[index]
		}
	}
	remaining := w.pendingOrder[:0]
	for _, key := range w.pendingOrder {
		seq, delivered := deliveredSeq[key]
		if delivered && w.pendingSeq[key] == seq {
			delete(w.pendingUpdates, key)
			delete(w.pendingSeq, key)
			continue
		}
		remaining = append(remaining, key)
	}
	w.pendingOrder = remaining
	if len(w.pendingOrder) > 0 && w.dispatchCond != nil {
		w.dispatchCond.Signal()
	}
}

func (w *Watcher) getAuthQueue() chan<- AuthUpdate {
	w.clientsMutex.RLock()
	defer w.clientsMutex.RUnlock()
	return w.authQueue
}

func (w *Watcher) stopDispatch() {
	if w.dispatchCancel != nil {
		w.dispatchCancel()
		w.dispatchCancel = nil
	}
	w.dispatchMu.Lock()
	w.pendingOrder = nil
	w.pendingUpdates = nil
	if w.dispatchCond != nil {
		w.dispatchCond.Broadcast()
	}
	w.dispatchMu.Unlock()
	w.clientsMutex.Lock()
	w.authQueue = nil
	w.clientsMutex.Unlock()
}

func authEqual(a, b *coreauth.Auth) bool {
	return reflect.DeepEqual(normalizeAuth(a), normalizeAuth(b))
}

func normalizeAuth(a *coreauth.Auth) *coreauth.Auth {
	if a == nil {
		return nil
	}
	clone := a.Clone()
	clone.CreatedAt = time.Time{}
	clone.UpdatedAt = time.Time{}
	clone.LastRefreshedAt = time.Time{}
	clone.NextRefreshAfter = time.Time{}
	clone.Runtime = nil
	clone.Quota.NextRecoverAt = time.Time{}
	return clone
}

func snapshotCoreAuths(cfg *config.Config, authDir string, parser synthesizer.PluginAuthParser) []*coreauth.Auth {
	ctx := &synthesizer.SynthesisContext{
		Config:           cfg,
		AuthDir:          authDir,
		Now:              time.Now(),
		IDGenerator:      synthesizer.NewStableIDGenerator(),
		PluginAuthParser: parser,
	}

	var out []*coreauth.Auth

	configSynth := synthesizer.NewConfigSynthesizer()
	if auths, err := configSynth.Synthesize(ctx); err == nil {
		out = append(out, auths...)
	}

	fileSynth := synthesizer.NewFileSynthesizer()
	if auths, err := fileSynth.Synthesize(ctx); err == nil {
		out = append(out, auths...)
	}

	return out
}
