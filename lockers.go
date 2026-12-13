package scheduler

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/google/uuid"
	"goforj.dev/cache"
	"goforj.dev/cache/cachecore"
)

// ownedLockStore is implemented by cache stores with atomic lease ownership.
type ownedLockStore interface {
	LockAcquire(context.Context, string, []byte, time.Duration) (bool, error)
	LockRelease(context.Context, string, []byte) (bool, error)
}

var (
	errLockNotAcquired = errors.New("could not acquire lock")
	// ErrLockOwnershipUnsupported reports that the backend cannot safely release an owned lease.
	ErrLockOwnershipUnsupported = errors.New("scheduler: backend does not support owner-aware lock release")
	errLockTTL                  = errors.New("scheduler: lock TTL must be positive")
)

// cacheLockKeyPrefix preserves the lease namespace used by earlier releases.
const cacheLockKeyPrefix = "__lock:gocron:lock:"

// memoryLeaseMu serializes scheduler lease operations on legacy single-process stores.
var memoryLeaseMu sync.Mutex

// LockerFunc adapts a function to satisfy gocron.Locker.
// @group Adapters
//
// Example: build a locker from a function
//
//	locker := scheduler.LockerFunc(func(ctx context.Context, key string) (gocron.Lock, error) {
//		return scheduler.LockFunc(func(context.Context) error { return nil }), nil
//	})
//	_, _ = locker.Lock(context.Background(), "job")
type LockerFunc func(ctx context.Context, key string) (gocron.Lock, error)

// Lock invokes the underlying function.
// @group Adapters
func (f LockerFunc) Lock(ctx context.Context, key string) (gocron.Lock, error) {
	return f(ctx, key)
}

// LockFunc adapts a function to satisfy gocron.Lock.
// @group Adapters
//
// Example: unlock via a function
//
//	lock := scheduler.LockFunc(func(context.Context) error { return nil })
//	_ = lock.Unlock(context.Background())
type LockFunc func(ctx context.Context) error

// Unlock invokes the underlying function.
// @group Adapters
//
// Example: invoke unlock on an adapted lock
//
//	lock := scheduler.LockFunc(func(context.Context) error { return nil })
//	_ = lock.Unlock(context.Background())
func (f LockFunc) Unlock(ctx context.Context) error {
	return f(ctx)
}

// CacheLocker adapts a cache lock API to gocron.Locker.
// It uses a single key per job and auto-expires after ttl.
type CacheLocker struct {
	client  cache.LockAPI
	ttl     time.Duration
	backend atomic.Pointer[cacheLeaseBackend]
}

// NewCacheLocker creates a CacheLocker with a cache lock client and TTL.
// The client must expose an owner-aware store or implement its acquisition
// and release operations directly. In-memory stores coordinate within one process.
// On first use, shared stores are checked with a disposable lease.
// The ttl is a lease duration: when it expires, another worker may acquire the
// same lock key. For long-running jobs, choose ttl >= worst-case runtime plus a
// safety buffer. If your runtime can exceed ttl, prefer a renewing/heartbeat lock strategy.
// @group Locking
//
// Example: use an in-memory cache driver
//
//	client := cache.NewCache(cache.NewMemoryStore(context.Background()))
//	locker := scheduler.NewCacheLocker(client, 10*time.Minute)
//	_, _ = locker.Lock(context.Background(), "job")
//
// Example: use the Redis cache driver
//
//	redisStore := rediscache.New(rediscache.Config{
//		Addr: "127.0.0.1:6379",
//	})
//	redisClient := cache.NewCache(redisStore)
//	redisLocker := scheduler.NewCacheLocker(redisClient, 10*time.Minute)
//	_, _ = redisLocker.Lock(context.Background(), "job")
func NewCacheLocker(client cache.LockAPI, ttl time.Duration) *CacheLocker {
	return &CacheLocker{client: client, ttl: ttl}
}

// Lock obtains an owner-aware cache lease for the job name.
// @group Locking
func (l *CacheLocker) Lock(ctx context.Context, key string) (gocron.Lock, error) {
	if l.ttl <= 0 {
		return nil, errLockTTL
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	backend, err := l.leaseBackend(ctx)
	if err != nil {
		return nil, err
	}
	// Use the same key as earlier Scheduler versions for rollout coordination.
	key = cacheLockKeyPrefix + key
	owner := []byte(uuid.NewString())
	acquired, err := backend.LockAcquire(ctx, key, owner, l.ttl)
	if err != nil {
		return nil, err
	}
	if !acquired {
		return nil, errLockNotAcquired
	}
	return LockFunc(func(ctx context.Context) error {
		_, err := backend.LockRelease(ctx, key, owner)
		return err
	}), nil
}

// cacheLeaseBackend holds the verified store for the lifetime of the locker.
type cacheLeaseBackend struct{ store ownedLockStore }

// leaseBackend reuses successful verification and lets a later attempt retry transient failures.
func (l *CacheLocker) leaseBackend(ctx context.Context) (ownedLockStore, error) {
	if backend := l.backend.Load(); backend != nil {
		return backend.store, nil
	}
	store, err := cacheLockBackend(ctx, l.client)
	if err != nil {
		return nil, err
	}
	l.backend.CompareAndSwap(nil, &cacheLeaseBackend{store: store})
	return l.backend.Load().store, nil
}

// cacheLockBackend selects explicitly owned operations or verifies a wrapped cache store.
func cacheLockBackend(ctx context.Context, client cache.LockAPI) (ownedLockStore, error) {
	if owned, ok := client.(ownedLockStore); ok {
		return owned, nil
	}
	source, ok := client.(interface{ Store() cachecore.Store })
	if !ok {
		return nil, ErrLockOwnershipUnsupported
	}
	store := source.Store()
	if store.Driver() == cachecore.DriverMemory {
		return memoryLeaseStore{Store: store}, nil
	}
	owned, ok := store.(ownedLockStore)
	if !ok {
		return nil, ErrLockOwnershipUnsupported
	}
	if err := verifyLeaseOwnership(ctx, owned); err != nil {
		return nil, err
	}
	return owned, nil
}

// verifyLeaseOwnership checks both release results on an isolated key. Older Cache
// wrappers expose the lease methods even when the wrapped store deletes by key.
func verifyLeaseOwnership(ctx context.Context, store ownedLockStore) error {
	key := cacheLockKeyPrefix + "probe:" + uuid.NewString()
	owner := []byte(uuid.NewString())
	acquired, err := store.LockAcquire(ctx, key, owner, time.Minute)
	if err != nil {
		return err
	}
	if !acquired {
		return ErrLockOwnershipUnsupported
	}
	released, err := store.LockRelease(ctx, key, []byte(uuid.NewString()))
	if err != nil {
		return err
	}
	if released {
		return ErrLockOwnershipUnsupported
	}
	released, err = store.LockRelease(ctx, key, owner)
	if err != nil {
		return err
	}
	if !released {
		return ErrLockOwnershipUnsupported
	}
	return nil
}

// memoryLeaseStore coordinates legacy GoForj memory leases in this process.
type memoryLeaseStore struct{ cachecore.Store }

// LockAcquire writes the owner while holding the memory lease guard.
func (s memoryLeaseStore) LockAcquire(ctx context.Context, key string, owner []byte, ttl time.Duration) (bool, error) {
	memoryLeaseMu.Lock()
	defer memoryLeaseMu.Unlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return s.Add(ctx, key, owner, ttl)
}

// LockRelease deletes a lease only when the memory store still holds its owner.
func (s memoryLeaseStore) LockRelease(ctx context.Context, key string, owner []byte) (bool, error) {
	memoryLeaseMu.Lock()
	defer memoryLeaseMu.Unlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	value, found, err := s.Get(ctx, key)
	if err != nil || !found || !bytes.Equal(value, owner) {
		return false, err
	}
	if err := s.Delete(ctx, key); err != nil {
		return false, err
	}
	return true, nil
}

// withHandlerLockName replaces the native wrapper's implicit name with the real handler.
func withHandlerLockName(locker gocron.Locker, wrapper, handler func(context.Context) error) gocron.Locker {
	wrapperName := runtime.FuncForPC(reflect.ValueOf(wrapper).Pointer()).Name()
	handlerName := runtime.FuncForPC(reflect.ValueOf(handler).Pointer()).Name()
	return LockerFunc(func(ctx context.Context, name string) (gocron.Lock, error) {
		if name == wrapperName {
			name = handlerName
		}
		return locker.Lock(ctx, name)
	})
}
