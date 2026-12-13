package scheduler

import (
	"context"
	"errors"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// redisClientWithoutEval models a client that cannot release leases atomically.
type redisClientWithoutEval interface {
	SetNX(context.Context, string, any, time.Duration) *redis.BoolCmd
	Del(context.Context, ...string) *redis.IntCmd
}

type mockRedisClient struct {
	setNXResult bool
	setNXErr    error
	delErr      error
	delCalls    int
	acquired    any
	acquiredKey string
	releasedKey string
	released    any
}

func (m *mockRedisClient) SetNX(ctx context.Context, key string, value interface{}, expiration time.Duration) *redis.BoolCmd {
	m.acquiredKey = key
	m.acquired = value
	return redis.NewBoolResult(m.setNXResult, m.setNXErr)
}

func (m *mockRedisClient) Del(ctx context.Context, keys ...string) *redis.IntCmd {
	m.delCalls++
	return redis.NewIntResult(int64(len(keys)), m.delErr)
}

// Eval records the token supplied to the compare-and-delete command.
func (m *mockRedisClient) Eval(_ context.Context, _ string, keys []string, args ...any) *redis.Cmd {
	m.releasedKey = keys[0]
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
	require.Equal(t, "gocron:lock:job1", client.acquiredKey)
	require.Equal(t, client.acquiredKey, client.releasedKey)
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
	client := struct{ redisClientWithoutEval }{&mockRedisClient{setNXResult: true}}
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

// TestSchedulerDependencyBoundary prevents unused Redis clients from inflating every scheduler build.
func TestSchedulerDependencyBoundary(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").CombinedOutput()
	require.NoError(t, err, string(out))
	for _, name := range strings.Fields(string(out)) {
		if name == "github.com/gomodule/redigo/redis" || strings.HasPrefix(name, "github.com/redis/go-redis/") || name == "goforj.dev/cache/driver/rediscache" {
			t.Fatalf("scheduler imports optional driver dependency %s", name)
		}
	}
}

// TestRedisLockerClientContract checks the real command signatures without connecting to Redis.
func TestRedisLockerClientContract(t *testing.T) {
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379"})
	t.Cleanup(func() { _ = client.Close() })
	locker := NewRedisLocker(client, time.Minute)
	require.True(t, locker.setNX.IsValid() && locker.eval.IsValid())
	for _, unsupported := range []any{nil, (*redis.Client)(nil), struct{}{}} {
		_, err := NewRedisLocker(unsupported, time.Minute).Lock(context.Background(), "job")
		require.ErrorIs(t, err, ErrLockOwnershipUnsupported)
	}
}

// TestRedisCommandShape rejects incompatible methods before acquiring a lease.
func TestRedisCommandShape(t *testing.T) {
	type acquire func(context.Context, string, any, time.Duration)
	for _, fn := range []any{
		func() {},
		func() bool { return true },
		func() *redis.BoolCmd { return nil },
		func(context.Context, string, any, ...time.Duration) *redis.BoolCmd { return nil },
		func(context.Context, string, any, int) *redis.BoolCmd { return nil },
	} {
		require.False(t, supportsCommand[acquire, redisAcquireResult](reflect.ValueOf(fn)))
	}
}

// legacyLocker uses the original client to test rolling deployments with both Redis libraries.
func legacyLocker(t *testing.T, addr string) *RedisLocker {
	t.Helper()
	client := redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { _ = client.Close() })
	return NewRedisLocker(client, time.Second)
}
