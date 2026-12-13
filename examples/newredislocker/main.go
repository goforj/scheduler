package main

import (
	"context"
	"github.com/gomodule/redigo/redis"
	"goforj.dev/scheduler/v2"
	"time"
)

func main() {
	// NewRedisLocker accepts a caller-owned Redigo pool or an existing go-redis client.
	// Both clients coordinate on the original gocron:lock: key prefix.
	// For new jobs, use NewCacheLocker with the Redis cache driver.
	// Cache locks use a different key prefix. Switch all workers for a job together.
	// Redis must allow EVAL for atomic release of the owner token.
	// The ttl is a lease duration: when it expires, another worker may acquire the
	// same lock key. For long-running jobs, choose ttl >= worst-case runtime plus a
	// safety buffer. If your runtime can exceed ttl, prefer a renewing/heartbeat lock strategy.

	// Example: create a redis-backed locker
	client := &redis.Pool{DialContext: func(ctx context.Context) (redis.Conn, error) {
		return redis.DialContext(ctx, "tcp", "127.0.0.1:6379")
	}}
	defer client.Close()
	locker := scheduler.NewRedisLocker(client, 10*time.Minute)
	_, _ = locker.Lock(context.Background(), "job")
}
