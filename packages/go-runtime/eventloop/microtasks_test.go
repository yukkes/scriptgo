package eventloop

import (
	"slices"
	"testing"
)

func TestMicrotasksEnqueueDuringDrain(t *testing.T) {
	var q Microtasks
	var result []int
	put := func(n int) func() { return func() { result = append(result, n) } }
	q.Enqueue(func() {
		put(1)()
		q.Enqueue(put(3))
		q.Enqueue(func() {
			put(4)()
			q.Enqueue(put(6))
		})
	})
	q.Enqueue(func() {
		put(2)()
		q.Enqueue(put(5))
	})
	if len(result) != 0 {
		t.Fatal("a queued callback ran synchronously")
	}
	q.Drain()
	q.Drain() // Empty drain must not re-run completed callbacks.
	q.Enqueue(put(7))
	q.Drain()
	if want := []int{1, 2, 3, 4, 5, 6, 7}; !slices.Equal(result, want) {
		t.Fatalf("got %v, want %v", result, want)
	}
}
