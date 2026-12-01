package auth

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
)

type countingStore struct {
	saveCount atomic.Int32
}

func (s *countingStore) List(context.Context) ([]*Auth, error) { return nil, nil }

func (s *countingStore) Save(context.Context, *Auth) (string, error) {
	s.saveCount.Add(1)
	return "", nil
}

func (s *countingStore) Delete(context.Context, string) error { return nil }

func TestWithSkipPersist_DisablesUpdatePersistence(t *testing.T) {
	store := &countingStore{}
	mgr := NewManager(store, nil, nil)
	auth := &Auth{
		ID:       "auth-1",
		Provider: "antigravity",
		Metadata: map[string]any{"type": "antigravity"},
	}

	if _, err := mgr.Register(WithSkipPersist(context.Background()), auth); err != nil {
		t.Fatalf("Register(skipPersist) returned error: %v", err)
	}
	if got := store.saveCount.Load(); got != 0 {
		t.Fatalf("expected 0 Save calls, got %d", got)
	}

	if _, err := mgr.Update(context.Background(), auth); err != nil {
		t.Fatalf("Update returned error: %v", err)
	}
	if got := store.saveCount.Load(); got != 1 {
		t.Fatalf("expected 1 Save call, got %d", got)
	}

	ctxSkip := WithSkipPersist(context.Background())
	if _, err := mgr.Update(ctxSkip, auth); err != nil {
		t.Fatalf("Update(skipPersist) returned error: %v", err)
	}
	if got := store.saveCount.Load(); got != 1 {
		t.Fatalf("expected Save call count to remain 1, got %d", got)
	}
}

func TestWithSkipPersist_DisablesRegisterPersistence(t *testing.T) {
	store := &countingStore{}
	mgr := NewManager(store, nil, nil)
	auth := &Auth{
		ID:       "auth-1",
		Provider: "antigravity",
		Metadata: map[string]any{"type": "antigravity"},
	}

	if _, err := mgr.Register(WithSkipPersist(context.Background()), auth); err != nil {
		t.Fatalf("Register(skipPersist) returned error: %v", err)
	}
	if got := store.saveCount.Load(); got != 0 {
		t.Fatalf("expected 0 Save calls, got %d", got)
	}
}

func TestPersist_SkipsConfigAPIKeyAuth(t *testing.T) {
	store := &countingStore{}
	mgr := NewManager(store, nil, nil)
	auth := &Auth{
		ID:       "codex:apikey:abc",
		Provider: "codex",
		Attributes: map[string]string{
			"api_key": "secret",
			"source":  "config:codex[abc]",
		},
		Metadata: map[string]any{"disable_cooling": true},
	}
	if _, err := mgr.Register(context.Background(), auth); err != nil {
		t.Fatalf("Register returned error: %v", err)
	}
	if got := store.saveCount.Load(); got != 0 {
		t.Fatalf("expected 0 Save calls for config api key, got %d", got)
	}
	mgr.MarkResult(context.Background(), Result{AuthID: auth.ID, Provider: "codex", Model: "gpt-5", Success: true})
	if got := store.saveCount.Load(); got != 0 {
		t.Fatalf("expected MarkResult to skip persist for config api key, got %d Save calls", got)
	}
}

type failingStore struct {
	saveCount atomic.Int32
}

func (s *failingStore) List(context.Context) ([]*Auth, error) { return nil, nil }

func (s *failingStore) Save(context.Context, *Auth) (string, error) {
	s.saveCount.Add(1)
	return "", errors.New("disk full")
}

func (s *failingStore) Delete(context.Context, string) error { return nil }

func TestRegisterReturnsPersistenceErrorAndRollsBack(t *testing.T) {
	store := &failingStore{}
	mgr := NewManager(store, nil, nil)
	auth := &Auth{
		ID:       "auth-1",
		Provider: "antigravity",
		Metadata: map[string]any{"type": "antigravity"},
	}

	if _, err := mgr.Register(context.Background(), auth); err == nil {
		t.Fatal("Register() error = nil, want a persistence error")
	}
	if _, ok := mgr.GetByID(auth.ID); ok {
		t.Fatal("Register() left the auth in runtime state after persistence failed")
	}
	if got := store.saveCount.Load(); got != 1 {
		t.Fatalf("Save calls = %d, want 1", got)
	}
}

type failAfterFirstSaveStore struct {
	calls atomic.Int32
}

func (s *failAfterFirstSaveStore) List(context.Context) ([]*Auth, error) { return nil, nil }

func (s *failAfterFirstSaveStore) Save(context.Context, *Auth) (string, error) {
	if s.calls.Add(1) > 1 {
		return "", errors.New("disk full")
	}
	return "", nil
}

func (s *failAfterFirstSaveStore) Delete(context.Context, string) error { return nil }

func TestUpdateReturnsPersistenceErrorAndKeepsPrevious(t *testing.T) {
	store := &failAfterFirstSaveStore{}
	mgr := NewManager(store, nil, nil)
	auth := &Auth{
		ID:       "auth-1",
		Provider: "antigravity",
		Label:    "old",
		Metadata: map[string]any{"type": "antigravity"},
	}
	if _, err := mgr.Register(context.Background(), auth); err != nil {
		t.Fatalf("Register() returned error: %v", err)
	}

	updated := auth.Clone()
	updated.Label = "new"
	if _, err := mgr.Update(context.Background(), updated); err == nil {
		t.Fatal("Update() error = nil, want a persistence error")
	}

	got, ok := mgr.GetByID(auth.ID)
	if !ok {
		t.Fatal("Update() removed the auth after persistence failed")
	}
	if got.Label != "old" {
		t.Fatalf("auth label = %q, want previous value %q", got.Label, "old")
	}
}
