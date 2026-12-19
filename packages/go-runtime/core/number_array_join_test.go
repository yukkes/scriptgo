package core

import (
	"math"
	"testing"
)

func TestJoinBoundedNumberArray(t *testing.T) {
	a := NewArray[float64]()
	if got := JoinBoundedNumberArray(a, asciiText("|")); got != "" {
		t.Fatalf("empty: %q", got.UTF8())
	}
	a.ResizeValid(6)
	a.Set(0, math.Copysign(0, -1))
	a.SetUndefined(1)
	a.Set(3, math.NaN())
	a.Set(4, math.Inf(1))
	a.Set(5, 1e-7)
	if got := JoinBoundedNumberArray(a, asciiText("|")).UTF8(); got != "0|||NaN|Infinity|1e-7" {
		t.Fatalf("joined: %q", got)
	}
	if got := JoinBoundedNumberArray(a, Text("\xd8\x00")); got.Length() != 21 || got.CharCodeAt(1) != 0xd800 {
		t.Fatalf("expected one preserved UTF-16 separator code unit at each gap, got %v code units", got.Length())
	}
}
