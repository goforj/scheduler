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
	setNX, eval reflect.Value
	ttl         time.Duration
}

// NewRedisLocker keeps existing go-redis clients on the original gocron:lock: key prefix.
// For new jobs, use NewCacheLocker with the Redis cache driver.
// Cache locks use a different key prefix. Switch all workers for a job together.
// The client must support Eval for atomic release of the owner token.
// The ttl is a lease duration: when it expires, another worker may acquire the
// same lock key. For long-running jobs, choose ttl >= worst-case runtime plus a
// safety buffer. If your runtime can exceed ttl, prefer a renewing/heartbeat lock strategy.
// @group Locking
//
// Example: create a redis-backed locker
//
//	client := redis.NewClient(&redis.Options{}) // replace with your client
//	locker := scheduler.NewRedisLocker(client, 10*time.Minute)
//	_, _ = locker.Lock(context.Background(), "job")
func NewRedisLocker(client any, ttl time.Duration) *RedisLocker {
	locker := &RedisLocker{ttl: ttl}
	v := reflect.ValueOf(client)
	if !v.IsValid() || (v.Kind() == reflect.Pointer && v.IsNil()) {
		return locker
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
//	client := redis.NewClient(&redis.Options{})
//	locker := scheduler.NewRedisLocker(client, 10*time.Minute)
//	lock, _ := locker.Lock(context.Background(), "job")
//	_ = lock.Unlock(context.Background())
func (l *RedisLocker) Lock(ctx context.Context, key string) (gocron.Lock, error) {
	if l.ttl <= 0 {
		return nil, errLockTTL
	}
	if err := ctx.Err(); err != nil {
		return nil, err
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
