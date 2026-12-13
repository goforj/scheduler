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
	require.NoError(t, first.Unlock(ctx))
	require.True(t, srv.Exists("gocron:lock:job"))
	require.NoError(t, second.Unlock(ctx))
	require.False(t, srv.Exists("gocron:lock:job"))
	require.NoError(t, pool.Close())
	_, err = locker.Lock(ctx, "job")
	require.Error(t, err)
}
