package eventloop

import (
	"slices"
	"testing"
)

func TestAllVoidUsesInputJobsThenActualFulfillmentTurn(t *testing.T) {
	var q Microtasks
	var order []string
	record := func(s string) func() { return func() { order = append(order, s) } }
	late, fulfill := Pending[struct{}](&q)
	ready := Resolve(&q, struct{}{})
	all := AllVoid(&q, ready, late, ready)
	ThenIgnoringVoid(all, record("all"))
	q.Enqueue(func() {
		record("late")()
		fulfill(struct{}{})
	})
	q.Enqueue(record("independent"))
	q.Drain()
	if !slices.Equal(order, []string{"late", "independent", "all"}) {
		t.Fatalf("wrong group ordering: %v", order)
	}

	ThenIgnoringVoid(AllVoid(&q), record("empty"))
	q.Enqueue(record("later"))
	q.Drain()
	if !slices.Equal(order, []string{"late", "independent", "all", "empty", "later"}) {
		t.Fatalf("empty runtime group must already be fulfilled: %v", order)
	}
}
