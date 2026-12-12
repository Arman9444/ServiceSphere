// Package pubsub fans out real-time messages (e.g. new notifications) to
// connected Server-Sent-Events streams. With Redis, a message published by a
// worker process reaches a browser connected to any API instance.
package pubsub

import (
	"context"
	"sync"

	"github.com/redis/go-redis/v9"
)

type Broker interface {
	Publish(ctx context.Context, channel string, msg []byte) error
	// Subscribe returns a channel of messages and a function that ends the subscription.
	Subscribe(ctx context.Context, channel string) (<-chan []byte, func())
}

// ---------- Redis ----------

type Redis struct{ rdb *redis.Client }

func NewRedis(rdb *redis.Client) *Redis { return &Redis{rdb: rdb} }

func (r *Redis) Publish(ctx context.Context, channel string, msg []byte) error {
	return r.rdb.Publish(ctx, channel, msg).Err()
}

func (r *Redis) Subscribe(ctx context.Context, channel string) (<-chan []byte, func()) {
	sub := r.rdb.Subscribe(ctx, channel)
	// Subscribe does not wait for Redis to confirm; without this, a message
	// published right after Subscribe returns could be missed. On error the
	// channel simply stays silent (callers treat live updates as best effort).
	_, _ = sub.Receive(ctx)
	out := make(chan []byte, 16)
	done := make(chan struct{})
	go func() {
		defer close(out)
		ch := sub.Channel()
		for {
			select {
			case <-done:
				return
			case m, ok := <-ch:
				if !ok {
					return
				}
				select {
				case out <- []byte(m.Payload):
				default: // slow consumer: drop rather than block Redis delivery
				}
			}
		}
	}()
	var once sync.Once
	return out, func() {
		once.Do(func() {
			close(done)
			_ = sub.Close()
		})
	}
}

// ---------- Memory ----------

type Memory struct {
	mu   sync.RWMutex
	subs map[string]map[chan []byte]struct{}
}

func NewMemory() *Memory { return &Memory{subs: map[string]map[chan []byte]struct{}{}} }

func (m *Memory) Publish(_ context.Context, channel string, msg []byte) error {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for ch := range m.subs[channel] {
		select {
		case ch <- msg:
		default:
		}
	}
	return nil
}

func (m *Memory) Subscribe(_ context.Context, channel string) (<-chan []byte, func()) {
	ch := make(chan []byte, 16)
	m.mu.Lock()
	if m.subs[channel] == nil {
		m.subs[channel] = map[chan []byte]struct{}{}
	}
	m.subs[channel][ch] = struct{}{}
	m.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			m.mu.Lock()
			delete(m.subs[channel], ch)
			m.mu.Unlock()
			close(ch)
		})
	}
}
