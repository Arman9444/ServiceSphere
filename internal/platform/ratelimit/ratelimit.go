// Package ratelimit implements fixed-window rate limiting.
//
// Fixed window: count requests per key in the current window (e.g. per minute).
// It is simple and cheap; its known weakness (up to 2x burst at window edges)
// is acceptable for abuse protection. The learning guide compares it with
// sliding windows and token buckets.
package ratelimit

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

type Result struct {
	Allowed    bool
	Remaining  int
	RetryAfter time.Duration
}

type Limiter interface {
	Allow(ctx context.Context, key string, limit int, window time.Duration) (Result, error)
}

// ---------- Redis ----------

// The Lua script makes INCR + PEXPIRE atomic, so a crash between them cannot
// leave a counter without an expiry (which would block the key forever).
var fixedWindowScript = redis.NewScript(`
local current = redis.call("INCR", KEYS[1])
if current == 1 then
  redis.call("PEXPIRE", KEYS[1], ARGV[1])
end
local ttl = redis.call("PTTL", KEYS[1])
return {current, ttl}
`)

type Redis struct{ rdb *redis.Client }

func NewRedis(rdb *redis.Client) *Redis { return &Redis{rdb: rdb} }

func (r *Redis) Allow(ctx context.Context, key string, limit int, window time.Duration) (Result, error) {
	bucket := time.Now().UnixMilli() / window.Milliseconds()
	k := "rl:" + key + ":" + strconv.FormatInt(bucket, 10)
	res, err := fixedWindowScript.Run(ctx, r.rdb, []string{k}, window.Milliseconds()).Int64Slice()
	if err != nil {
		return Result{Allowed: true}, err // fail open: Redis outage must not take the API down
	}
	count, ttl := int(res[0]), time.Duration(res[1])*time.Millisecond
	if count > limit {
		return Result{Allowed: false, RetryAfter: ttl}, nil
	}
	return Result{Allowed: true, Remaining: limit - count}, nil
}

// ---------- Memory ----------

type window struct {
	count int
	reset time.Time
}

type Memory struct {
	mu      sync.Mutex
	windows map[string]*window
	now     func() time.Time
}

func NewMemory() *Memory { return &Memory{windows: map[string]*window{}, now: time.Now} }

func (m *Memory) Allow(_ context.Context, key string, limit int, win time.Duration) (Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	w, ok := m.windows[key]
	if !ok || now.After(w.reset) {
		if len(m.windows) > 50_000 {
			for k, v := range m.windows {
				if now.After(v.reset) {
					delete(m.windows, k)
				}
			}
		}
		w = &window{reset: now.Add(win)}
		m.windows[key] = w
	}
	w.count++
	if w.count > limit {
		return Result{Allowed: false, RetryAfter: w.reset.Sub(now)}, nil
	}
	return Result{Allowed: true, Remaining: limit - w.count}, nil
}
