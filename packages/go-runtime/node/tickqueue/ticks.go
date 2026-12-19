// Package tickqueue owns the Node-style queue separate from microtasks.
package tickqueue

import "github.com/yukkes/scriptgo/packages/go-runtime/eventloop"

type Queue struct {
	ticks eventloop.Microtasks
}

func (q *Queue) Enqueue(callback func()) { q.ticks.Enqueue(callback) }

// AfterTurn runs nextTick before microtasks. A microtask can queue a tick
// but cannot interrupt the batch of other pending microtasks.
func (q *Queue) AfterTurn(microtasks *eventloop.Microtasks) {
	for {
		q.ticks.Drain()
		microtasks.Drain()
		if !q.ticks.Pending() {
			return
		}
	}
}

// AfterESMEntry is for the initial top-level evaluation only. The pending
// microtasks are in the V8 turn already evaluating the module.
func (q *Queue) AfterESMEntry(microtasks *eventloop.Microtasks) {
	microtasks.Drain()
	q.AfterTurn(microtasks)
}
