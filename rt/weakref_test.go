package rt

import (
	"runtime"
	"testing"
)

func TestWeakRefCollectsUnreachable(t *testing.T) {
	live := NewObject("x", 1.0)
	liveRef := NewWeakRef[Value](live)

	var deadRef *WeakRef[Value]
	func() {
		tmp := NewObject("y", 2.0)
		deadRef = NewWeakRef[Value](tmp)
		if deadRef.Deref() != tmp {
			t.Fatalf("expected deref to return target while reachable")
		}
	}()

	for i := 0; i < 4; i++ {
		runtime.GC()
	}
	if got := deadRef.Deref(); !IsUndefined(got) {
		t.Fatalf("expected collected WeakRef.Deref() to be undefined, got %#v", got)
	}
	if got := liveRef.Deref(); got != live {
		t.Fatalf("expected live WeakRef.Deref() to preserve identity, got %#v", got)
	}
	runtime.KeepAlive(live)
}
