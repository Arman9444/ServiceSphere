package pubsub_test

import (
	"context"
	"testing"
	"time"

	"github.com/Arman9444/ServiceSphere/internal/platform/pubsub"
	"github.com/Arman9444/ServiceSphere/internal/testutil"
)

// A message published right after Subscribe returns must arrive (the Redis
// broker waits for the subscription to be confirmed), only on its channel,
// and nothing arrives after unsubscribe.
func TestBrokers(t *testing.T) {
	for name, b := range map[string]pubsub.Broker{
		"memory": pubsub.NewMemory(),
		"redis":  pubsub.NewRedis(testutil.NewRedis(t)),
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			ch, unsubscribe := b.Subscribe(ctx, "user:1")
			other, unsubOther := b.Subscribe(ctx, "user:2")
			defer unsubOther()
			if err := b.Publish(ctx, "user:1", []byte("hello")); err != nil {
				t.Fatal(err)
			}
			select {
			case m := <-ch:
				if string(m) != "hello" {
					t.Fatalf("got %q", m)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("message published right after Subscribe was lost")
			}
			select {
			case m := <-other:
				t.Fatalf("message leaked to another channel: %q", m)
			case <-time.After(100 * time.Millisecond):
			}
			unsubscribe()
			unsubscribe() // idempotent
			_ = b.Publish(ctx, "user:1", []byte("late"))
			select {
			case m, ok := <-ch:
				if ok {
					t.Fatalf("received %q after unsubscribe", m)
				}
			case <-time.After(300 * time.Millisecond):
			}
		})
	}
}
