package integration_test

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gomodule/redigo/redis"
	"github.com/stretchr/testify/require"
	"goforj.dev/scheduler/v2"
)

// TestRedigoLease checks pool reuse, legacy keys and ownership across expiry.
func TestRedigoLease(t *testing.T) {
	srv := miniredis.RunT(t)
	pool := &redis.Pool{MaxActive: 1, MaxIdle: 1, DialContext: func(ctx context.Context) (redis.Conn, error) { return redis.DialContext(ctx, "tcp", srv.Addr()) }}
	defer pool.Close()
	ctx := t.Context()
	locker := scheduler.NewRedisLocker(pool, time.Second)
	first, err := locker.Lock(ctx, "job")
	require.NoError(t, err)
	token, err := srv.Get("gocron:lock:job")
	require.NoError(t, err)
	require.NotEmpty(t, token)
	require.Equal(t, time.Second, srv.TTL("gocron:lock:job"))
	peer := &redis.Pool{DialContext: pool.DialContext}
	defer peer.Close()
	other := scheduler.NewRedisLocker(peer, time.Second)
	_, err = other.Lock(ctx, "job")
	require.EqualError(t, err, "could not acquire lock")
	srv.FastForward(time.Second)
	second, err := other.Lock(ctx, "job")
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

// TestRedisLockerErrors checks validation and transport errors before and after acquisition.
func TestRedisLockerErrors(t *testing.T) {
	srv := miniredis.RunT(t)
	pool := &redis.Pool{DialContext: func(ctx context.Context) (redis.Conn, error) {
		return redis.DialContext(ctx, "tcp", srv.Addr())
	}}
	defer pool.Close()
	ctx := t.Context()
	_, err := scheduler.NewRedisLocker(pool, 0).Lock(ctx, "job")
	require.ErrorContains(t, err, "lock TTL must be positive")
	locker := scheduler.NewRedisLocker(pool, time.Minute)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = locker.Lock(canceled, "job")
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, srv.TotalConnectionCount())
	lock, err := locker.Lock(ctx, "job")
	require.NoError(t, err)
	srv.SetError("ERR command rejected")
	require.ErrorContains(t, lock.Unlock(ctx), "command rejected")
	_, err = locker.Lock(ctx, "other")
	require.ErrorContains(t, err, "command rejected")
	require.True(t, srv.Exists("gocron:lock:job"))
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
		_, err := scheduler.NewRedisLocker(pool, time.Second).Lock(t.Context(), "job")
		require.ErrorIs(t, err, scheduler.ErrLockOwnershipUnsupported)
	}
	require.True(t, c.closed)
}

// TestRedisLeasePrecision ensures millisecond encoding never shortens the requested lease.
func TestRedisLeasePrecision(t *testing.T) {
	srv := miniredis.RunT(t)
	pool := &redis.Pool{DialContext: func(ctx context.Context) (redis.Conn, error) {
		return redis.DialContext(ctx, "tcp", srv.Addr())
	}}
	defer pool.Close()
	for _, ttl := range []time.Duration{1, time.Millisecond, time.Millisecond + 1, 1900 * time.Microsecond} {
		lock, err := scheduler.NewRedisLocker(pool, ttl).Lock(t.Context(), "precision")
		require.NoError(t, err)
		got := srv.TTL("gocron:lock:precision")
		require.GreaterOrEqual(t, got, ttl)
		require.Less(t, got-ttl, time.Millisecond)
		require.NoError(t, lock.Unlock(t.Context()))
	}
}
