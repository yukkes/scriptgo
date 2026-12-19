package eventloop

import (
	"slices"
	"testing"
)

func TestRaceSelectsFirstObservationRatherThanFirstInput(t *testing.T) {
	var q Microtasks
	var order []string
	late, resolve := Pending[float64](&q)
	q.Enqueue(func() {
		order = append(order, "late")
		resolve(1)
	})
	ready := Resolve(&q, float64(2))
	group := Race(&q, late, ready)
	ThenVoid(group, func(n float64) {
		order = append(order, "winner")
		if n != 2 {
			t.Fatalf("race winner = %v, want 2", n)
		}
	})
	q.Enqueue(func() { order = append(order, "independent") })
	q.Drain()
	if !slices.Equal(order, []string{"late", "independent", "winner"}) {
		t.Fatalf("race ordering = %v", order)
	}
}
