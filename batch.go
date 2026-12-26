package laraowl

import (
	"context"
	"sync"
	"time"

	"github.com/laraowl/laraowl-go/internal/buffer"
)

// One collector owns the deadline. Two send slots bound both retries and live traffic.
func (c *Client) run() {
	defer close(c.done)
	slots := make(chan struct{}, 2)
	var wg sync.WaitGroup
	defer wg.Wait()
	send := func(id string, body []byte, n int, replay bool) {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			ok, retry := c.sender.Send(context.Background(), c.config.ServerURL, body, id, true)
			switch {
			case ok:
				c.sent.Add(uint64(n))
			case retry && !replay && c.pending.Save(id, body):
				return
			case retry && replay:
				return
			default:
				c.dropped.Add(uint64(n))
			}
			if replay {
				c.pending.Remove(id)
			}
		}()
	}
	var tick <-chan time.Time
	if c.pending.Path != "" {
		timer := time.NewTicker(time.Minute)
		defer timer.Stop()
		tick = timer.C
		c.pending.Replay(send)
	}
	var deadline <-chan time.Time
	var timer *time.Timer
	var batch buffer.Batch
	flush := func() {
		body, n := batch.Drain()
		if n == 0 {
			return
		}
		timer.Stop()
		deadline = nil
		send(identity(), body, n, false)
	}
	for {
		select {
		case raw, open := <-c.queue:
			if !open {
				flush()
				return
			}
			c.buffered.Add(-int64(len(raw)))
			if !batch.CanAdd(raw) {
				flush()
			}
			if batch.Empty() {
				timer = time.NewTimer(time.Second)
				deadline = timer.C
			}
			batch.Add(raw)
			if batch.Full() {
				flush()
			}
		case <-deadline:
			flush()
		case <-tick:
			wg.Wait()
			c.pending.Replay(send)
		}
	}
}
