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

func TestAwaitSubscribesOnBothSidesOfSettlement(t *testing.T) {
	var queue Microtasks
	p, settle := Pending[int](&queue)
	var result []int
	Await(p, func(n int) { result = append(result, n) })
	settle(4)
	settle(5)
	Await(p, func(n int) { result = append(result, n) })
	if len(result) != 0 {
		t.Fatal("await resumed synchronously")
	}
	queue.Drain()
	if !slices.Equal(result, []int{4, 4}) {
		t.Fatalf("got %v, want original settlement twice", result)
	}
}

func TestIgnoredAndUnitPromiseReactionsWaitForTheirTurn(t *testing.T) {
	var queue Microtasks
	var trace []string
	unit := Resolve(&queue, struct{}{})
	ThenIgnoringVoid(unit, func() { trace = append(trace, "unit") })
	pending, settle := Pending[int](&queue)
	child := ThenIgnoring(pending, func() int {
		trace = append(trace, "pending")
		return 7
	})
	ThenVoid(child, func(n int) {
		if n != 7 {
			t.Fatalf("ignored reaction's child = %d, want 7", n)
		}
		trace = append(trace, "child")
	})
	queue.Drain()
	if !slices.Equal(trace, []string{"unit"}) {
		t.Fatalf("before settlement = %q", trace)
	}
	settle(999)
	queue.Enqueue(func() { trace = append(trace, "queued") })
	queue.Drain()
	if want := []string{"unit", "pending", "queued", "child"}; !slices.Equal(trace, want) {
		t.Fatalf("after settlement = %q, want %q", trace, want)
	}
}
