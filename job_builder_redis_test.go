package scheduler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

type mockRedisClient struct {
	setNXResult bool
	setNXErr    error
	delErr      error
	delCalls    int
	acquired    any
	released    any
}

func (m *mockRedisClient) SetNX(ctx context.Context, key string, value interface{}, expiration time.Duration) *redis.BoolCmd {
	m.acquired = value
	return redis.NewBoolResult(m.setNXResult, m.setNXErr)
}

func (m *mockRedisClient) Del(ctx context.Context, keys ...string) *redis.IntCmd {
	m.delCalls++
	return redis.NewIntResult(int64(len(keys)), m.delErr)
}

// Eval records the token supplied to the compare-and-delete command.
func (m *mockRedisClient) Eval(_ context.Context, _ string, _ []string, args ...any) *redis.Cmd {
	m.released = args[0]
	return redis.NewCmdResult(int64(1), m.delErr)
}

func TestRedisLockerSuccess(t *testing.T) {
	client := &mockRedisClient{setNXResult: true}
	locker := NewRedisLocker(client, time.Minute)

	lock, err := locker.Lock(context.Background(), "job1")
	require.NoError(t, err)
	require.NotNil(t, lock)
	require.NoError(t, lock.Unlock(context.Background()))
	require.Zero(t, client.delCalls)
	require.Equal(t, client.acquired, client.released)
	require.NotEmpty(t, client.acquired)
}

func TestRedisLockerNotAcquired(t *testing.T) {
	client := &mockRedisClient{setNXResult: false}
	locker := NewRedisLocker(client, time.Minute)

	_, err := locker.Lock(context.Background(), "job1")
	require.ErrorIs(t, err, errLockNotAcquired)
}

func TestRedisLockerSetNXError(t *testing.T) {
	client := &mockRedisClient{setNXErr: errors.New("boom")}
	locker := NewRedisLocker(client, time.Minute)

	_, err := locker.Lock(context.Background(), "job1")
	require.EqualError(t, err, "boom")
}

// TestRedisLockerRequiresOwnedRelease avoids creating an unreleaseable or unsafe lease.
func TestRedisLockerRequiresOwnedRelease(t *testing.T) {
	client := struct{ redisLockerClient }{&mockRedisClient{setNXResult: true}}
	_, err := NewRedisLocker(client, time.Minute).Lock(context.Background(), "job")
	require.ErrorIs(t, err, ErrLockOwnershipUnsupported)
	_, err = NewRedisLocker(client, 0).Lock(context.Background(), "job")
	require.ErrorIs(t, err, errLockTTL)
}

// TestRedisLockerReleaseError verifies transport errors reach the caller.
func TestRedisLockerReleaseError(t *testing.T) {
	expected := errors.New("eval interrupted")
	client := &mockRedisClient{setNXResult: true, delErr: expected}
	lock, err := NewRedisLocker(client, time.Minute).Lock(context.Background(), "job")
	require.NoError(t, err)
	require.ErrorIs(t, lock.Unlock(context.Background()), expected)
}

// TestRedisLockerCanceledContextSkipsBackend verifies cancellation before SetNX or Eval.
func TestRedisLockerCanceledContextSkipsBackend(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := NewRedisLocker(nil, time.Minute).Lock(ctx, "job")
	require.ErrorIs(t, err, context.Canceled)
}
