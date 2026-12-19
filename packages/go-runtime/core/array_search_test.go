package core

import (
	"math"
	"testing"
)

func TestTypedArraySearch(t *testing.T) {
	a := NewArray[float64]()
	a.Set(4294967294, 3)
	a.Set(5, 3)
	a.Set(9, math.NaN())
	a.Set(11, math.Copysign(0, -1))
	a.SetUndefined(2)
	if ArrayIndexOf(a, float64(3)) != 5 || ArrayIndexOf(a, math.NaN()) != -1 ||
		!ArrayIncludes(a, math.NaN()) || ArrayIndexOf(a, float64(0)) != 11 ||
		ArrayIncludes(a, float64(2)) {
		t.Fatal("typed search lost first index, hole, NaN or signed-zero semantics")
	}
	a.Delete(5)
	if ArrayIndexOf(a, float64(3)) != 4294967294 {
		t.Fatal("sparse search did not preserve the widened canonical index")
	}
	type entry struct{ n float64 }
	x, y := &entry{3}, &entry{3}
	b := NewArray[*entry]()
	b.Set(1, x)
	if ArrayIndexOf(b, x) != 1 || ArrayIncludes(b, y) {
		t.Fatal("search did not use reference identity")
	}
}
