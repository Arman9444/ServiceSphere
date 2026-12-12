package cache_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Arman9444/ServiceSphere/internal/platform/cache"
	"github.com/Arman9444/ServiceSphere/internal/testutil"
)

func TestCaches(t *testing.T) {
	for name, c := range map[string]cache.Cache{
		"memory": cache.NewMemory(),
		"redis":  cache.NewRedis(testutil.NewRedis(t)),
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			if _, ok, err := c.Get(ctx, "missing"); ok || err != nil {
				t.Fatalf("missing key: ok=%v err=%v", ok, err)
			}
			for _, k := range []string{"svc:1", "svc:2", "other:1"} {
				if err := c.Set(ctx, k, []byte(k), time.Minute); err != nil {
					t.Fatal(err)
				}
			}
			if v, ok, err := c.Get(ctx, "svc:1"); !ok || err != nil || string(v) != "svc:1" {
				t.Fatalf("get = %q %v %v", v, ok, err)
			}
			if err := c.DeletePrefix(ctx, "svc:"); err != nil {
				t.Fatal(err)
			}
			for k, want := range map[string]bool{"svc:1": false, "svc:2": false, "other:1": true} {
				if _, ok, _ := c.Get(ctx, k); ok != want {
					t.Errorf("after DeletePrefix(svc:), %s present = %v, want %v", k, ok, want)
				}
			}
			if err := c.Delete(ctx, "other:1"); err != nil {
				t.Fatal(err)
			}
			if _, ok, _ := c.Get(ctx, "other:1"); ok {
				t.Error("Delete did not remove the key")
			}

			// Cache-aside: the loader runs once, then the cached value is served.
			calls := 0
			load := func(context.Context) (map[string]int, error) { calls++; return map[string]int{"n": 7}, nil }
			for i := 0; i < 2; i++ {
				v, err := cache.GetJSON(ctx, c, "json", time.Minute, load)
				if err != nil || v["n"] != 7 {
					t.Fatalf("GetJSON = %v, %v", v, err)
				}
			}
			if calls != 1 {
				t.Errorf("loader ran %d times, want 1", calls)
			}
			// A loader error is returned and nothing is cached.
			boom := errors.New("db down")
			if _, err := cache.GetJSON(ctx, c, "err", time.Minute, func(context.Context) (int, error) { return 0, boom }); !errors.Is(err, boom) {
				t.Fatalf("loader error = %v", err)
			}
			if _, ok, _ := c.Get(ctx, "err"); ok {
				t.Error("a failed load was cached")
			}
		})
	}
}
