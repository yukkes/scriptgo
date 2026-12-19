package eventloop

import (
	"slices"
	"testing"
)

func TestPromiseReactionsShareMicrotaskFIFO(t *testing.T) {
	var queue Microtasks
	var order []int
	p := Resolve(&queue, 4)
	child := Then(p, func(n int) int {
		order = append(order, n)
		return n + 2
	})
	queue.Enqueue(func() { order = append(order, 5) })
	ThenVoid(child, func(n int) { order = append(order, n) })
	ThenVoid(child, func(n int) { order = append(order, n+1) })
	queue.Enqueue(func() { order = append(order, 9) })
	if len(order) != 0 {
		t.Fatal("a Promise reaction ran synchronously")
	}
	queue.Drain()
	ThenVoid(child, func(n int) { order = append(order, n+2) })
	queue.Drain()
	if want := []int{4, 5, 9, 6, 7, 8}; !slices.Equal(order, want) {
		t.Fatalf("got %v, want %v", order, want)
	}
}
