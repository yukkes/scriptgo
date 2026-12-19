package eventloop

import (
	"reflect"
	"testing"
)

func TestResolveOnlyExecutorRunsNowAndSettlesOnce(t *testing.T) {
	var queue Microtasks
	got := []int{1}
	promise := New(&queue, func(resolve func(int)) {
		got = append(got, 2)
		queue.Enqueue(func() {
			resolve(4)
			resolve(99)
		})
	})
	Await(promise, func(n int) { got = append(got, n) })
	got = append(got, 3)
	queue.Drain()
	if want := []int{1, 2, 3, 4}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestVoidExecutorRemainsPendingUntilItsEscapedResolver(t *testing.T) {
	var queue Microtasks
	var resolver func()
	calls := 0
	promise := NewVoid(&queue, func(complete func()) { resolver = complete })
	Await(promise, func(struct{}) { calls++ })
	queue.Drain()
	if calls != 0 || resolver == nil {
		t.Fatalf("executor did not run synchronously or promise was prematurely fulfilled: %d", calls)
	}
	resolver()
	resolver()
	queue.Drain()
	if calls != 1 {
		t.Fatalf("resolved once: got %d calls", calls)
	}
}
