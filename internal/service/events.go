package service

import (
	"context"
	"sync"
	"time"

	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull-rpc/telemetry"
	"github.com/v-grabko1999/seagull_example/contracts"
)

// The append-only room also acts as a transactional outbox. The normal
// response wakes the dispatcher. Polling covers a lost response, including a
// node dying immediately after commit. One goroutine owns the delivery cursor.
// A new server has no live subscribers to old events. Clients reload history.
func (s *Chat) Watch(parent context.Context, registry *rpc.Registry, deliver func(context.Context, contracts.Message)) (func(), error) {
	last, err := s.room.LastID(parent)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	wake := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		const batchSize = 128
		for {
			select {
			case <-ctx.Done():
				return
			case <-wake:
			case <-tick.C:
			}
			for ctx.Err() == nil {
				messages, err := s.room.Since(ctx, last, batchSize)
				if err != nil {
					if ctx.Err() == nil {
						s.logger.WarnContext(ctx, "retrying room events")
					}
					break
				}
				for _, msg := range messages {
					delivery := ctx
					if parent := s.delivery.take(msg.Author, msg.OperationID); parent != nil {
						delivery = parent(ctx)
					}
					deliver(delivery, contracts.Message(msg))
					last = msg.ID
				}
				if len(messages) < batchSize {
					break
				}
			}
		}
	}()
	registry.AfterSuccess("Chat.Send", func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	return func() { cancel(); <-done }, nil
}

// The committed row can be read before the writer receives its reply.
// Remember the sampled parent before dispatch. A bounded ring also expires
// denied, replayed or failed sends without delaying delivery or persisting
// anything in the room. Keys never become span attributes.
type deliveryKey struct{ author, operation string }
type deliveryOrigins struct {
	mu    sync.Mutex
	ring  []deliveryKey
	next  int
	byKey map[deliveryKey]telemetry.Origin
}

func (s *Chat) ObserveDelivery(r rpc.Request, operation string) {
	parent := s.telemetry.Capture(r.Context)
	if parent == nil || len(operation) == 0 || len(operation) > 80 {
		return
	}
	key := deliveryKey{r.Session.Get("user"), operation}
	d := &s.delivery
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.byKey == nil {
		d.byKey = make(map[deliveryKey]telemetry.Origin)
		d.ring = make([]deliveryKey, 1024)
	}
	if _, ok := d.byKey[key]; ok {
		return
	}
	delete(d.byKey, d.ring[d.next])
	d.ring[d.next] = key
	d.next = (d.next + 1) % len(d.ring)
	d.byKey[key] = parent
}
func (d *deliveryOrigins) take(author, op string) telemetry.Origin {
	d.mu.Lock()
	defer d.mu.Unlock()
	key := deliveryKey{author, op}
	parent := d.byKey[key]
	delete(d.byKey, key)
	return parent
}
