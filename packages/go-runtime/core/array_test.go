package core

import (
	"math"
	"testing"
)

func TestSparseArrayStates(t *testing.T) {
	a := NewArray[float64]()
	a.Set(0, 3)
	a.SetUndefined(2)
	if a.Length() != 3 || a.GetPresent(0) != 3 || a.State(1) != 0 || a.State(2) != 2 || !a.Has(2) {
		t.Fatal("value/hole/present undefined were not kept distinct")
	}
	a.Delete(2)
	if a.Length() != 3 || a.Has(2) {
		t.Fatal("deleting a key resized the array or left it present")
	}
	a.Set(4294967294, 5)
	if a.Length() != 4294967295 || a.GetPresent(4294967294) != 5 || a.Has(4294967295) {
		t.Fatal("wrong limit for canonical array index")
	}
	a.ResizeValid(1)
	a.ResizeValid(3)
	if a.State(2) != 0 || a.State(4294967294) != 0 || a.GetPresent(math.Copysign(0, -1)) != 3 {
		t.Fatal("resize retained a deleted element or lost retained prefix")
	}
}
