package main

import (
	"context"
	"github.com/redis/go-redis/v9"
	"goforj.dev/scheduler/v2"
	"time"
)

func main() {
	// NewRedisLocker keeps existing go-redis clients on the original gocron:lock: key prefix.
	// For new jobs, use NewCacheLocker with the Redis cache driver.
	// Cache locks use a different key prefix. Switch all workers for a job together.
	// The client must support Eval for atomic release of the owner token.
	// The ttl is a lease duration: when it expires, another worker may acquire the
	// same lock key. For long-running jobs, choose ttl >= worst-case runtime plus a
	// safety buffer. If your runtime can exceed ttl, prefer a renewing/heartbeat lock strategy.

	// Example: create a redis-backed locker
	client := redis.NewClient(&redis.Options{}) // replace with your client
	locker := scheduler.NewRedisLocker(client, 10*time.Minute)
	_, _ = locker.Lock(context.Background(), "job")
}
