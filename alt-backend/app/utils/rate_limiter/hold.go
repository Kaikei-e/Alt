package rate_limiter

import (
	"context"
	"maps"
	"sync"
	"time"
)

// NamespaceImageWarm covers the images cmd/harvester's warmer may not ask for again yet.
const NamespaceImageWarm = "image_warm"

// HoldStore remembers keys for a while and then forgets them.
type HoldStore interface {
	SetHold(ctx context.Context, key, owner string, ttl time.Duration) error
	// HoldRemaining is zero when nothing holds key.
	HoldRemaining(ctx context.Context, key string) (time.Duration, error)
}

// Holds keeps an origin from being asked the same thing again before its answer can have changed.
type Holds struct {
	store     HoldStore
	namespace string
	owner     string
}

func NewHolds(store HoldStore, namespace, owner string) *Holds {
	return &Holds{store: store, namespace: namespace, owner: owner}
}

// Hold bars id for ttl.
func (h *Holds) Hold(ctx context.Context, id string, ttl time.Duration) error {
	return h.store.SetHold(ctx, h.namespace+":"+id, h.owner, ttl)
}

// Held reports whether id is still barred.
func (h *Holds) Held(ctx context.Context, id string) (bool, error) {
	remaining, err := h.store.HoldRemaining(ctx, h.namespace+":"+id)
	return remaining > 0, err
}

// LocalHoldStore is the ModeLocal store. Its holds end with the process.
type LocalHoldStore struct {
	mu    sync.Mutex
	until map[string]time.Time
}

func NewLocalHoldStore() *LocalHoldStore {
	return &LocalHoldStore{until: map[string]time.Time{}}
}

func (s *LocalHoldStore) SetHold(_ context.Context, key, _ string, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	maps.DeleteFunc(s.until, func(_ string, until time.Time) bool { return !until.After(now) })
	s.until[key] = now.Add(ttl)
	return nil
}

func (s *LocalHoldStore) HoldRemaining(_ context.Context, key string) (time.Duration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return max(0, time.Until(s.until[key])), nil
}
