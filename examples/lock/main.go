package main

import (
	"context"
	"github.com/gomodule/redigo/redis"
	"goforj.dev/scheduler/v2"
	"time"
)

func main() {
	// Lock obtains a lock for the job name.

	// Example: acquire a lock
	client := &redis.Pool{MaxIdle: 2, DialContext: func(ctx context.Context) (redis.Conn, error) {
		return redis.DialContext(ctx, "tcp", "127.0.0.1:6379",
			redis.DialConnectTimeout(3*time.Second),
			redis.DialReadTimeout(3*time.Second),
			redis.DialWriteTimeout(3*time.Second),
		)
	}}
	defer client.Close()
	locker := scheduler.NewRedisLocker(client, 10*time.Minute)
	lock, err := locker.Lock(context.Background(), "job")
	if err != nil {
		return
	}
	_ = lock.Unlock(context.Background())
}
