package scheduler

import (
	"context"
	"io"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/google/uuid"
)

// redisReleaseLease deletes only the lease that supplied the token.
const redisReleaseLease = `if redis.call("get", KEYS[1]) == ARGV[1] then
	return redis.call("del", KEYS[1])
end
return 0`

// RedisLocker is a simple gocron Locker backed by redis NX locks.
// It uses a single key per job and auto-expires after ttl.
type RedisLocker struct {
	getContext func(context.Context) (io.Closer, error)
	ttl        time.Duration
}

// NewRedisLocker uses a caller-owned Redigo pool and the gocron:lock: key prefix.
// For new jobs, use NewCacheLocker with the Redis cache driver.
// Cache locks use a different key prefix. Switch all workers for a job together.
// Redis must allow EVAL for atomic release of the owner token.
// The ttl is a lease duration: when it expires, another worker may acquire the
// same lock key. For long-running jobs, choose ttl >= worst-case runtime plus a
// safety buffer. If your runtime can exceed ttl, prefer a renewing/heartbeat lock strategy.
// @group Locking
//
// Example: create a Redis-backed locker
//
//	client := &redis.Pool{MaxIdle: 2, DialContext: func(ctx context.Context) (redis.Conn, error) {
//		return redis.DialContext(ctx, "tcp", "127.0.0.1:6379",
//			redis.DialConnectTimeout(3*time.Second),
//			redis.DialReadTimeout(3*time.Second),
//			redis.DialWriteTimeout(3*time.Second),
//		)
//	}}
//	defer client.Close()
//	locker := scheduler.NewRedisLocker(client, 10*time.Minute)
//	_ = locker
func NewRedisLocker[C io.Closer](pool interface {
	GetContext(context.Context) (C, error)
}, ttl time.Duration) *RedisLocker {
	// Infer Redigo's connection type so jobs without Redis need no Redis client dependency.
	return &RedisLocker{ttl: ttl, getContext: func(ctx context.Context) (io.Closer, error) {
		return pool.GetContext(ctx)
	}}
}

// Lock obtains a lock for the job name.
// @group Locking
//
// Example: acquire a lock
//
//	client := &redis.Pool{MaxIdle: 2, DialContext: func(ctx context.Context) (redis.Conn, error) {
//		return redis.DialContext(ctx, "tcp", "127.0.0.1:6379",
//			redis.DialConnectTimeout(3*time.Second),
//			redis.DialReadTimeout(3*time.Second),
//			redis.DialWriteTimeout(3*time.Second),
//		)
//	}}
//	defer client.Close()
//	locker := scheduler.NewRedisLocker(client, 10*time.Minute)
//	lock, err := locker.Lock(context.Background(), "job")
//	if err != nil {
//		return
//	}
//	_ = lock.Unlock(context.Background())
func (l *RedisLocker) Lock(ctx context.Context, key string) (gocron.Lock, error) {
	if l.ttl <= 0 {
		return nil, errLockTTL
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key = "gocron:lock:" + key
	owner := uuid.NewString()
	// Round up to Redis precision without overflowing the largest duration.
	ttlMillis := 1 + (l.ttl - 1).Milliseconds()
	reply, err := l.poolCommand(ctx, "SET", key, owner, "NX", "PX", ttlMillis)
	if err != nil {
		return nil, err
	}
	if reply == nil {
		return nil, errLockNotAcquired
	}
	return LockFunc(func(ctx context.Context) error {
		_, err := l.poolCommand(ctx, "EVAL", redisReleaseLease, 1, key, owner)
		return err
	}), nil
}

// poolCommand releases the borrowed connection even if its context support is missing.
func (l *RedisLocker) poolCommand(ctx context.Context, name string, args ...any) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	conn, err := l.getContext(ctx)
	if err != nil {
		return nil, err
	}
	if conn == nil {
		return nil, ErrLockOwnershipUnsupported
	}
	defer conn.Close()
	cmd, ok := conn.(interface {
		DoContext(context.Context, string, ...any) (any, error)
	})
	if !ok {
		return nil, ErrLockOwnershipUnsupported
	}
	return cmd.DoContext(ctx, name, args...)
}
