package scheduler

import (
	"context"
	"reflect"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/google/uuid"
)

// redisReleaseLease deletes only the lease that supplied the token.
const redisReleaseLease = `if redis.call("get", KEYS[1]) == ARGV[1] then
	return redis.call("del", KEYS[1])
end
return 0`

// redisAcquireResult keeps the concrete Redis command type out of the scheduler import graph.
type redisAcquireResult interface{ Result() (bool, error) }

// redisReleaseResult exposes only the transport error from the atomic release script.
type redisReleaseResult interface{ Err() error }

// supportsCommand verifies the bound method once, including the variadic Eval arguments.
func supportsCommand[Args, Result any](method reflect.Value) bool {
	if !method.IsValid() {
		return false
	}
	got, want := method.Type(), reflect.TypeFor[Args]()
	if got.NumOut() != 1 || !got.Out(0).Implements(reflect.TypeFor[Result]()) || got.NumIn() != want.NumIn() || got.IsVariadic() != want.IsVariadic() {
		return false
	}
	for i := range want.NumIn() {
		if got.In(i) != want.In(i) {
			return false
		}
	}
	return true
}

// RedisLocker is a simple gocron Locker backed by redis NX locks.
// It uses a single key per job and auto-expires after ttl.
type RedisLocker struct {
	setNX, eval, getContext reflect.Value
	ttl                     time.Duration
}

// NewRedisLocker accepts a caller-owned Redigo pool or an existing go-redis client.
// Both clients coordinate on the original gocron:lock: key prefix.
// For new jobs, use NewCacheLocker with the Redis cache driver.
// Cache locks use a different key prefix. Switch all workers for a job together.
// Redis must allow EVAL for atomic release of the owner token.
// The ttl is a lease duration: when it expires, another worker may acquire the
// same lock key. For long-running jobs, choose ttl >= worst-case runtime plus a
// safety buffer. If your runtime can exceed ttl, prefer a renewing/heartbeat lock strategy.
// @group Locking
//
// Example: create a redis-backed locker
//
//	client := &redis.Pool{DialContext: func(ctx context.Context) (redis.Conn, error) {
//		return redis.DialContext(ctx, "tcp", "127.0.0.1:6379")
//	}}
//	defer client.Close()
//	locker := scheduler.NewRedisLocker(client, 10*time.Minute)
//	_, _ = locker.Lock(context.Background(), "job")
func NewRedisLocker(client any, ttl time.Duration) *RedisLocker {
	locker := &RedisLocker{ttl: ttl}
	v := reflect.ValueOf(client)
	if !v.IsValid() || (v.Kind() == reflect.Pointer && v.IsNil()) {
		return locker
	}
	// Bind the pool method without importing a Redis client or TLS into every scheduler.
	if get := v.MethodByName("GetContext"); get.IsValid() {
		t := get.Type()
		if t.NumIn() == 1 && t.In(0) == reflect.TypeFor[context.Context]() && t.NumOut() == 2 && t.Out(0).Implements(reflect.TypeFor[interface{ Close() error }]()) && t.Out(1) == reflect.TypeFor[error]() {
			locker.getContext = get
			return locker
		}
	}
	// go-redis returns concrete command pointers. Bind both methods before acquiring
	// any lease so an unsupported client can never leave a lock behind.
	setNX, eval := v.MethodByName("SetNX"), v.MethodByName("Eval")
	if supportsCommand[func(context.Context, string, any, time.Duration), redisAcquireResult](setNX) &&
		supportsCommand[func(context.Context, string, []string, ...any), redisReleaseResult](eval) {
		locker.setNX, locker.eval = setNX, eval
	}
	return locker
}

// Lock obtains a lock for the job name.
// @group Locking
//
// Example: acquire a lock
//
//	client := &redis.Pool{DialContext: func(ctx context.Context) (redis.Conn, error) {
//		return redis.DialContext(ctx, "tcp", "127.0.0.1:6379")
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
	if l.getContext.IsValid() {
		return l.lockPool(ctx, "gocron:lock:"+key, uuid.NewString())
	}
	if !l.setNX.IsValid() {
		return nil, ErrLockOwnershipUnsupported
	}
	key = "gocron:lock:" + key
	owner := uuid.NewString()
	cmd := l.setNX.Call([]reflect.Value{reflect.ValueOf(ctx), reflect.ValueOf(key), reflect.ValueOf(owner), reflect.ValueOf(l.ttl)})[0]
	locked, err := cmd.Interface().(redisAcquireResult).Result()
	if err != nil {
		return nil, err
	}
	if !locked {
		return nil, errLockNotAcquired
	}
	return LockFunc(func(ctx context.Context) error {
		cmd := l.eval.Call([]reflect.Value{reflect.ValueOf(ctx), reflect.ValueOf(redisReleaseLease), reflect.ValueOf([]string{key}), reflect.ValueOf(owner)})[0]
		return cmd.Interface().(redisReleaseResult).Err()
	}), nil
}

// poolCommand releases the borrowed connection even if its context support is missing.
func (l *RedisLocker) poolCommand(ctx context.Context, name string, args ...any) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	result := l.getContext.Call([]reflect.Value{reflect.ValueOf(ctx)})
	if !result[1].IsNil() {
		return nil, result[1].Interface().(error)
	}
	conn, ok := result[0].Interface().(interface{ Close() error })
	if !ok {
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

// lockPool uses the legacy key and token format so deployments can roll between clients.
func (l *RedisLocker) lockPool(ctx context.Context, key, owner string) (gocron.Lock, error) {
	reply, err := l.poolCommand(ctx, "SET", key, owner, "NX", "PX", max(1, l.ttl.Milliseconds()))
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
