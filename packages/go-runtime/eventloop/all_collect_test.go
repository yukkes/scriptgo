package eventloop

import (
	"slices"
	"testing"
)

func TestAllCollectPreservesInputOrderAndOneResult(t *testing.T) {
	var q Microtasks
	first, resolveFirst := Pending[float64](&q)
	second := Resolve(&q, float64(2))
	var order []string
	result := AllCollect(&q, func(values []float64) *[]float64 {
		order = append(order, "collect")
		return &values
	}, first, second)
	ThenVoid(result, func(values *[]float64) {
		order = append(order, "first")
		if !slices.Equal(*values, []float64{7, 2}) {
			t.Errorf("order: %v", *values)
		}
		(*values)[0] = 9
	})
	ThenVoid(result, func(values *[]float64) {
		order = append(order, "second")
		if !slices.Equal(*values, []float64{9, 2}) {
			t.Errorf("result identity changed: %v", *values)
		}
	})
	q.Enqueue(func() {
		order = append(order, "ready")
		resolveFirst(7)
	})
	q.Enqueue(func() { order = append(order, "independent") })
	q.Drain()
	if !slices.Equal(order, []string{"ready", "independent", "collect", "first", "second"}) {
		t.Fatalf("turn order: %v", order)
	}
}
