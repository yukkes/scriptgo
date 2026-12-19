package timerqueue

import (
	"slices"
	"testing"

	"github.com/yukkes/scriptgo/packages/go-runtime/eventloop"
)

func TestMinimumDrainsMicrotasksBetweenTimerCallbacks(t *testing.T) {
	var timers Minimum
	var microtasks eventloop.Microtasks
	var trace []string
	microtasks.Enqueue(func() { trace = append(trace, "initial microtask") })
	timers.Schedule(func() {
		trace = append(trace, "first timer")
		timers.Schedule(func() { trace = append(trace, "new timer") })
		microtasks.Enqueue(func() { trace = append(trace, "timer microtask") })
	})
	timers.Schedule(func() { trace = append(trace, "second timer") })
	timers.Drain(&microtasks)
	timers.Drain(&microtasks)
	want := []string{"initial microtask", "first timer", "timer microtask", "second timer", "new timer"}
	if !slices.Equal(trace, want) {
		t.Fatalf("timer trace = %q, want %q", trace, want)
	}
}
