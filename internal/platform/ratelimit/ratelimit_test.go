package ratelimit_test

import (
	"context"
	"testing"
	"time"

	"github.com/Arman9444/ServiceSphere/internal/platform/ratelimit"
	"github.com/Arman9444/ServiceSphere/internal/testutil"
)

// Both limiters must behave the same: N requests per window per key, then
// refusals with a Retry-After, and keys are independent.
func TestLimiters(t *testing.T) {
	for name, l := range map[string]ratelimit.Limiter{
		"memory": ratelimit.NewMemory(),
		"redis":  ratelimit.NewRedis(testutil.NewRedis(t)),
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			for i := 1; i <= 3; i++ {
				r, err := l.Allow(ctx, "k1", 3, time.Minute)
				if err != nil || !r.Allowed || r.Remaining != 3-i {
					t.Fatalf("request %d = %+v, %v; want allowed with %d remaining", i, r, err, 3-i)
				}
			}
			r, err := l.Allow(ctx, "k1", 3, time.Minute)
			if err != nil || r.Allowed || r.RetryAfter <= 0 || r.RetryAfter > time.Minute {
				t.Fatalf("4th request = %+v, %v; want refused with 0 < RetryAfter <= 1m", r, err)
			}
			if r, _ := l.Allow(ctx, "k2", 3, time.Minute); !r.Allowed {
				t.Fatal("a different key was limited")
			}
		})
	}
}

// A Redis outage must not take the API down: the limiter fails open.
func TestRedisLimiterFailsOpen(t *testing.T) {
	rdb := testutil.NewRedis(t)
	l := ratelimit.NewRedis(rdb)
	_ = rdb.Close()
	r, err := l.Allow(context.Background(), "k", 1, time.Minute)
	if err == nil || !r.Allowed {
		t.Fatalf("closed Redis = %+v, %v; want allowed with an error", r, err)
	}
}
