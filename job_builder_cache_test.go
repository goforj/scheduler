package scheduler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/goforj/cache"
	"github.com/goforj/cache/cachecore"
	"github.com/stretchr/testify/require"
)

type mockCacheLockClient struct {
	tryLockResult bool
	tryLockErr    error
	unlockErr     error
	unlockCalls   int
}

func (m *mockCacheLockClient) TryLock(key string, ttl time.Duration) (bool, error) {
	return m.tryLockResult, m.tryLockErr
}

func (m *mockCacheLockClient) WithContext(context.Context) cache.LockAPI {
	return m
}

func (m *mockCacheLockClient) Lock(key string, ttl, timeout time.Duration) (bool, error) {
	return m.tryLockResult, m.tryLockErr
}

func (m *mockCacheLockClient) Unlock(key string) error {
	m.unlockCalls++
	return m.unlockErr
}

// LockAcquire exposes a backend lease acquisition for tests.
func (m *mockCacheLockClient) LockAcquire(_ context.Context, key string, _ []byte, ttl time.Duration) (bool, error) {
	return m.TryLock(key, ttl)
}

// LockRelease exposes a backend lease release for tests.
func (m *mockCacheLockClient) LockRelease(_ context.Context, key string, _ []byte) (bool, error) {
	err := m.Unlock(key)
	return err == nil, err
}

func TestCacheLockerSuccess(t *testing.T) {
	client := &mockCacheLockClient{tryLockResult: true}
	locker := NewCacheLocker(client, time.Minute)

	lock, err := locker.Lock(context.Background(), "job1")
	require.NoError(t, err)
	require.NotNil(t, lock)
	require.NoError(t, lock.Unlock(context.Background()))
	require.Equal(t, 1, client.unlockCalls)
}

func TestCacheLockerNotAcquired(t *testing.T) {
	client := &mockCacheLockClient{tryLockResult: false}
	locker := NewCacheLocker(client, time.Minute)

	_, err := locker.Lock(context.Background(), "job1")
	require.ErrorIs(t, err, errLockNotAcquired)
}

func TestCacheLockerTryLockError(t *testing.T) {
	client := &mockCacheLockClient{tryLockErr: errors.New("boom")}
	locker := NewCacheLocker(client, time.Minute)

	_, err := locker.Lock(context.Background(), "job1")
	require.EqualError(t, err, "boom")
}

func TestCacheLockerUnlockError(t *testing.T) {
	client := &mockCacheLockClient{
		tryLockResult: true,
		unlockErr:     errors.New("unlock failed"),
	}
	locker := NewCacheLocker(client, time.Minute)

	lock, err := locker.Lock(context.Background(), "job1")
	require.NoError(t, err)
	require.EqualError(t, lock.Unlock(context.Background()), "unlock failed")
	require.Equal(t, 1, client.unlockCalls)
}

// TestExpiredCacheLeaseCannotDeleteSuccessor verifies lease ownership using the actual memory store.
func TestExpiredCacheLeaseCannotDeleteSuccessor(t *testing.T) {
	ctx := context.Background()
	client := cache.NewCache(cache.NewMemoryStore(ctx))
	first, err := NewCacheLocker(client, 10*time.Millisecond).Lock(ctx, "job")
	require.NoError(t, err)

	locker := NewCacheLocker(client, time.Minute)
	require.Eventually(t, func() bool {
		_, err := locker.Lock(ctx, "job")
		return err == nil
	}, time.Second, time.Millisecond)

	require.NoError(t, first.Unlock(ctx))
	_, err = locker.Lock(ctx, "job")
	require.ErrorIs(t, err, errLockNotAcquired)
}

// TestCacheLockerRejectsBlindRelease ensures a legacy key-only client never acquires a lease.
func TestCacheLockerRejectsBlindRelease(t *testing.T) {
	var client struct{ cache.LockAPI }
	client.LockAPI = &mockCacheLockClient{tryLockResult: true}
	_, err := NewCacheLocker(client, time.Minute).Lock(context.Background(), "job")
	require.ErrorIs(t, err, ErrLockOwnershipUnsupported)
	_, err = NewCacheLocker(client, 0).Lock(context.Background(), "job")
	require.ErrorIs(t, err, errLockTTL)
}

// TestWrappedLegacyMemoryLeaseCannotDeleteSuccessor covers the Cache wrapper's blind fallback.
func TestWrappedLegacyMemoryLeaseCannotDeleteSuccessor(t *testing.T) {
	ctx := context.Background()
	store, err := cachecore.WrapStore(cache.NewMemoryStore(ctx), cachecore.BaseConfig{
		EncryptionKey: []byte("0123456789abcdef0123456789abcdef"),
	})
	require.NoError(t, err)
	client := cache.NewCache(store)
	first, err := NewCacheLocker(client, 10*time.Millisecond).Lock(ctx, "job")
	require.NoError(t, err)
	long := NewCacheLocker(client, time.Minute)
	var next gocron.Lock
	require.Eventually(t, func() bool {
		next, err = long.Lock(ctx, "job")
		return err == nil
	}, time.Second, time.Millisecond)
	require.NoError(t, first.Unlock(ctx))
	_, err = long.Lock(ctx, "job")
	require.ErrorIs(t, err, errLockNotAcquired)
	require.NoError(t, next.Unlock(ctx))
}

// legacySharedStore models a store whose conditional Add is valid but whose Delete is key-only.
type legacySharedStore struct{ cachecore.Store }

// Driver advertises a shared backend so the in-process memory fallback cannot apply.
func (legacySharedStore) Driver() cachecore.Driver { return cachecore.DriverRedis }

// TestCacheLockerRejectsWrappedBlindRelease verifies that matching method signatures are insufficient.
func TestCacheLockerRejectsWrappedBlindRelease(t *testing.T) {
	ctx := context.Background()
	raw := legacySharedStore{cache.NewMemoryStore(ctx)}
	wrapped, err := cachecore.WrapStore(raw, cachecore.BaseConfig{MaxValueBytes: 2048})
	require.NoError(t, err)
	for _, store := range []cachecore.Store{raw, wrapped} {
		_, err := NewCacheLocker(cache.NewCache(store), time.Minute).Lock(ctx, "job")
		require.ErrorIs(t, err, ErrLockOwnershipUnsupported)
	}
	_, found, err := raw.Get(ctx, "__lock:gocron:lock:job")
	require.NoError(t, err)
	require.False(t, found)
}

// trackedOwnedStore supplies owner-aware operations and tracks probe use.
type trackedOwnedStore struct {
	memoryLeaseStore
	acquisitions  int
	releases      int
	failAcquire   error
	denyAcquire   bool
	failRelease   error
	failReleaseAt int
	loseLease     bool
}

// Driver exercises the shared-store path with a deterministic backing store.
func (s *trackedOwnedStore) Driver() cachecore.Driver { return cachecore.DriverRedis }

// LockAcquire simulates a transient failure before checking real ownership.
func (s *trackedOwnedStore) LockAcquire(ctx context.Context, key string, owner []byte, ttl time.Duration) (bool, error) {
	s.acquisitions++
	if s.failAcquire != nil {
		return false, s.failAcquire
	}
	if s.denyAcquire {
		return false, nil
	}
	return s.memoryLeaseStore.LockAcquire(ctx, key, owner, ttl)
}

// LockRelease counts ownership comparisons made by the probe and the job.
func (s *trackedOwnedStore) LockRelease(ctx context.Context, key string, owner []byte) (bool, error) {
	s.releases++
	if s.releases == s.failReleaseAt {
		return false, s.failRelease
	}
	if s.loseLease {
		return false, nil
	}
	return s.memoryLeaseStore.LockRelease(ctx, key, owner)
}

// TestCacheLockerRetriesAndReusesOwnershipProbe verifies the per-locker capability check.
func TestCacheLockerRetriesAndReusesOwnershipProbe(t *testing.T) {
	ctx := context.Background()
	transient := errors.New("temporary acquisition failure")
	store := &trackedOwnedStore{
		memoryLeaseStore: memoryLeaseStore{Store: cache.NewMemoryStore(ctx)},
		failAcquire:      transient,
	}
	locker := NewCacheLocker(cache.NewCache(store), time.Minute)
	_, err := locker.Lock(ctx, "job")
	require.ErrorIs(t, err, transient)
	store.failAcquire = nil

	lock, err := locker.Lock(ctx, "job")
	require.NoError(t, err)
	require.Equal(t, 3, store.acquisitions)
	require.Equal(t, 2, store.releases)
	require.NoError(t, lock.Unlock(ctx))

	lock, err = locker.Lock(ctx, "job")
	require.NoError(t, err)
	require.Equal(t, 4, store.acquisitions)
	require.Equal(t, 3, store.releases)
	require.NoError(t, lock.Unlock(ctx))
}

// TestCacheLockerRejectsIncompleteOwnershipProbe verifies that jobs remain untouched on failed probes.
func TestCacheLockerRejectsIncompleteOwnershipProbe(t *testing.T) {
	ctx := context.Background()
	transient := errors.New("temporary release failure")
	cases := []struct {
		name  string
		store trackedOwnedStore
		want  error
	}{
		{"cannot acquire probe", trackedOwnedStore{denyAcquire: true}, ErrLockOwnershipUnsupported},
		{"cannot compare wrong owner", trackedOwnedStore{failRelease: transient, failReleaseAt: 1}, transient},
		{"cannot release probe", trackedOwnedStore{failRelease: transient, failReleaseAt: 2}, transient},
		{"owner token lost", trackedOwnedStore{loseLease: true}, ErrLockOwnershipUnsupported},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := tc.store
			store.memoryLeaseStore = memoryLeaseStore{Store: cache.NewMemoryStore(ctx)}
			locker := NewCacheLocker(cache.NewCache(&store), time.Minute)
			_, err := locker.Lock(ctx, "job")
			require.ErrorIs(t, err, tc.want)
			_, found, err := store.Get(ctx, "__lock:gocron:lock:job")
			require.NoError(t, err)
			require.False(t, found)
		})
	}
}

// TestCacheLockerCanceledContextSkipsBackend verifies cancellation before creating any lease.
func TestCacheLockerCanceledContextSkipsBackend(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client := &mockCacheLockClient{tryLockErr: errors.New("backend should not be called")}
	_, err := NewCacheLocker(client, time.Minute).Lock(ctx, "job")
	require.ErrorIs(t, err, context.Canceled)
}

// deleteFailureStore retains the stored owner when the backend cannot delete.
type deleteFailureStore struct {
	cachecore.Store
	err error
}

// Delete returns the configured backend failure.
func (s deleteFailureStore) Delete(context.Context, string) error { return s.err }

// TestMemoryLeaseCancellationAndReleaseError verifies failed releases never hide a held lease.
func TestMemoryLeaseCancellationAndReleaseError(t *testing.T) {
	ctx := context.Background()
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	failure := errors.New("delete failed")
	store := memoryLeaseStore{Store: deleteFailureStore{Store: cache.NewMemoryStore(ctx), err: failure}}
	owner := []byte("one")
	acquired, err := store.LockAcquire(canceled, "job", owner, time.Minute)
	require.ErrorIs(t, err, context.Canceled)
	require.False(t, acquired)
	acquired, err = store.LockAcquire(ctx, "job", owner, time.Minute)
	require.NoError(t, err)
	require.True(t, acquired)
	released, err := store.LockRelease(canceled, "job", owner)
	require.ErrorIs(t, err, context.Canceled)
	require.False(t, released)
	released, err = store.LockRelease(ctx, "job", owner)
	require.ErrorIs(t, err, failure)
	require.False(t, released)
	acquired, err = store.LockAcquire(ctx, "job", []byte("another"), time.Minute)
	require.NoError(t, err)
	require.False(t, acquired)
}
