// Package eventloop holds the queues needed by the generated program.
package eventloop

// Microtasks is a zero-value-ready, single-threaded FIFO for queueMicrotask.
// Drain runs after the initial synchronous program returns. Fulfillment
// reactions use this same queue. It has no timers, I/O, nextTick or goroutines.
type Microtasks struct {
	pending []func()
}

// Enqueue schedules a statically nonthrowing callback.
func (q *Microtasks) Enqueue(callback func()) {
	q.pending = append(q.pending, callback)
}

// Pending reports whether another turn has queued work.
func (q *Microtasks) Pending() bool { return len(q.pending) != 0 }

// Drain runs the preexisting batch before newly queued callbacks. Alternating
// buffers release completed callbacks and avoid growth from long chains that
// keep scheduling a bounded batch.
func (q *Microtasks) Drain() {
	var batch []func()
	for len(q.pending) != 0 {
		batch, q.pending = q.pending, batch[:0]
		for i, run := range batch {
			batch[i] = nil
			run()
		}
	}
}
