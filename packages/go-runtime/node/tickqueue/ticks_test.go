package tickqueue

import (
	"slices"
	"testing"

	"github.com/yukkes/scriptgo/packages/go-runtime/eventloop"
)

func TestFirstDrainDependsOnTheEntryMode(t *testing.T) {
	for _, fixture := range []struct {
		name string
		esm  bool
		want []string
	}{
		{"CommonJS", false, []string{"tick", "micro", "micro after tick", "tick after micro"}},
		{"ESM", true, []string{"micro", "tick", "tick after micro", "micro after tick"}},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			var micro eventloop.Microtasks
			var ticks Queue
			var logs []string
			ticks.Enqueue(func() {
				logs = append(logs, "tick")
				micro.Enqueue(func() { logs = append(logs, "micro after tick") })
			})
			micro.Enqueue(func() {
				logs = append(logs, "micro")
				ticks.Enqueue(func() { logs = append(logs, "tick after micro") })
			})
			if fixture.esm {
				ticks.AfterESMEntry(&micro)
			} else {
				ticks.AfterTurn(&micro)
			}
			if !slices.Equal(logs, fixture.want) {
				t.Fatalf("queue trace = %q, want %q", logs, fixture.want)
			}
		})
	}
}
