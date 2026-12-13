package scheduler

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gomodule/redigo/redis"
	"github.com/stretchr/testify/require"
)

// TestRedigoLease checks pool reuse, legacy keys and ownership across expiry.
func TestRedigoLease(t *testing.T) {
	srv := miniredis.RunT(t)
	pool := &redis.Pool{MaxActive: 1, MaxIdle: 1, DialContext: func(ctx context.Context) (redis.Conn, error) { return redis.DialContext(ctx, "tcp", srv.Addr()) }}
	defer pool.Close()
	ctx := t.Context()
	locker := NewRedisLocker(pool, time.Second)
	first, err := locker.Lock(ctx, "job")
	require.NoError(t, err)
	require.True(t, srv.Exists("gocron:lock:job"))
	_, err = locker.Lock(ctx, "job")
	require.ErrorIs(t, err, errLockNotAcquired)
	srv.FastForward(time.Second)
	second, err := locker.Lock(ctx, "job")
	require.NoError(t, err)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	require.ErrorIs(t, first.Unlock(canceled), context.Canceled)
	require.NoError(t, first.Unlock(ctx))
	require.True(t, srv.Exists("gocron:lock:job"))
	require.NoError(t, second.Unlock(ctx))
	require.False(t, srv.Exists("gocron:lock:job"))
	require.NoError(t, pool.Close())
	_, err = locker.Lock(ctx, "job")
	require.Error(t, err)
}

// TestMixedClientsContend verifies that neither client releases a successor's lease.
func TestMixedClientsContend(t *testing.T) {
	srv := miniredis.RunT(t)
	pool := &redis.Pool{DialContext: func(ctx context.Context) (redis.Conn, error) { return redis.DialContext(ctx, "tcp", srv.Addr()) }}
	defer pool.Close()
	native := NewRedisLocker(pool, time.Second)
	legacy := legacyLocker(t, srv.Addr())
	ctx := t.Context()
	for _, pair := range [][2]*RedisLocker{{native, legacy}, {legacy, native}} {
		first, err := pair[0].Lock(ctx, "shared")
		require.NoError(t, err)
		_, err = pair[1].Lock(ctx, "shared")
		require.ErrorIs(t, err, errLockNotAcquired)
		srv.FastForward(time.Second)
		second, err := pair[1].Lock(ctx, "shared")
		require.NoError(t, err)
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		require.ErrorIs(t, first.Unlock(canceled), context.Canceled)
		require.NoError(t, first.Unlock(ctx))
		_, err = pair[0].Lock(ctx, "shared")
		require.ErrorIs(t, err, errLockNotAcquired)
		require.NoError(t, second.Unlock(ctx))
	}
}

type unsupportedPool struct{ conn redis.Conn }

// GetContext returns a connection without context support to check failure before acquisition.
func (p unsupportedPool) GetContext(context.Context) (redis.Conn, error) { return p.conn, nil }

type unsupportedConn struct {
	redis.Conn
	closed bool
}

// Close records the return of the rejected connection to its pool.
func (c *unsupportedConn) Close() error { c.closed = true; return nil }

// TestRejectedConnections verifies unsupported pools cannot acquire a lease or leak a connection.
func TestRejectedConnections(t *testing.T) {
	c := &unsupportedConn{}
	for _, pool := range []unsupportedPool{{}, {conn: c}} {
		_, err := NewRedisLocker(pool, time.Second).Lock(t.Context(), "job")
		require.ErrorIs(t, err, ErrLockOwnershipUnsupported)
	}
	require.True(t, c.closed)
}
