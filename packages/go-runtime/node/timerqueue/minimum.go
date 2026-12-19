// Package timerqueue handles the Go backend's selected minimum-delay timers.
package timerqueue

import (
	"time"

	"github.com/yukkes/scriptgo/packages/go-runtime/eventloop"
)

type task struct {
	at  time.Time
	run func()
}

// Minimum is a single-threaded FIFO for supported ref'ed, one-shot timers
// with the same minimum delay. There are no handles, cancellation, or I/O.
type Minimum struct {
	pending []task
}

func (q *Minimum) Schedule(callback func()) {
	q.pending = append(q.pending, task{time.Now().Add(time.Millisecond), callback})
}

// Drain runs the common microtask queue before timers and again after each
// callback. Reuse two buffers; timers enqueued inside a callback cannot
// precede existing timers with the same delay.
func (q *Minimum) Drain(microtasks *eventloop.Microtasks) {
	q.DrainTurns(microtasks.Drain)
}

// DrainTurns supplies the full nextTick/microtask checkpoint after each
// callback when a program needs the additional independent queue.
func (q *Minimum) DrainTurns(checkpoint func()) {
	checkpoint()
	var batch []task
	for len(q.pending) != 0 {
		batch, q.pending = q.pending, batch[:0]
		for i, item := range batch {
			batch[i] = task{}
			if delay := time.Until(item.at); delay > 0 {
				time.Sleep(delay)
			}
			item.run()
			checkpoint()
		}
	}
}
