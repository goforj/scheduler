package scheduler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/goforj/cache"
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
