package scheduler

import (
	"context"
	"crypto/sha256"
	"fmt"
	"time"

	"github.com/goforj/cache/cachecore"
)

// OccurrenceStore atomically creates a claim when the key is absent.
type OccurrenceStore interface {
	// Add returns false when the claim already exists.
	Add(context.Context, string, []byte, time.Duration) (bool, error)
}

// isNullCache rejects Cache's opt-out driver for policies that require stored state.
func isNullCache(store any) bool {
	driver, ok := store.(interface{ Driver() cachecore.Driver })
	return ok && driver.Driver() == cachecore.DriverNull
}

// occurrencePolicy is shared by executions of one registered job.
type occurrencePolicy struct {
	store OccurrenceStore
	key   func(context.Context) (string, error)
	ttl   time.Duration
}

// claim keeps the claim until its retention expires, including when the task fails.
func (p occurrencePolicy) claim(ctx context.Context, name string) (bool, error) {
	key, err := p.key(ctx)
	if err != nil {
		return false, err
	}
	if key == "" {
		return false, fmt.Errorf("scheduler: occurrence ID is required")
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	// Frame the name so different name and ID pairs always have distinct input.
	digest := sha256.Sum256(fmt.Appendf(nil, "%d:%s%s", len(name), name, key))
	return p.store.Add(ctx, fmt.Sprintf("__scheduler:occurrence:%x", digest), []byte{1}, p.ttl)
}

// PauseStore persists a fleet-wide pause flag across scheduler instances.
// Implementations must support concurrent reads and writes.
type PauseStore interface {
	// Paused reads the flag shared by all replicas.
	Paused(context.Context) (bool, error)
	// SetPaused writes the shared flag.
	SetPaused(context.Context, bool) error
}

// cachePauseStore keeps a pause flag in a caller-owned cache.
type cachePauseStore struct {
	store cachecore.Store
	key   string
	ttl   time.Duration
}

// NewCachePauseStore creates a shared pause flag that expires after ttl.
// Use the same storage-capable cache backend, prefix, and key on every scheduler replica.
// Use a persistent PauseStore implementation for a pause that must remain until resumed.
// @group Runtime control
//
// Example: configure a pause flag on a cache store
//
//	store := cache.NewMemoryStore(context.Background())
//	pause, err := scheduler.NewCachePauseStore(store, "reporting", 30*time.Minute)
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	if err := pause.SetPaused(context.Background(), true); err != nil {
//		fmt.Println(err)
//	}
func NewCachePauseStore(store cachecore.Store, key string, ttl time.Duration) (PauseStore, error) {
	if store == nil || key == "" || ttl <= 0 {
		return nil, fmt.Errorf("scheduler: pause cache, key, and positive TTL are required")
	}
	if isNullCache(store) {
		return nil, fmt.Errorf("scheduler: the null cache cannot retain shared pause state")
	}
	return cachePauseStore{store: store, key: "__scheduler:pause:" + key, ttl: ttl}, nil
}

// Paused reads the flag and preserves cache read errors.
func (s cachePauseStore) Paused(ctx context.Context) (bool, error) {
	_, found, err := s.store.Get(ctx, s.key)
	return found, err
}

// SetPaused creates or removes the named flag.
func (s cachePauseStore) SetPaused(ctx context.Context, paused bool) error {
	if paused {
		return s.store.Set(ctx, s.key, []byte{1}, s.ttl)
	}
	return s.store.Delete(ctx, s.key)
}
