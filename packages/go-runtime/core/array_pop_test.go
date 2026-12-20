package core

import "testing"

func TestPopTypedHolesAndAliases(t *testing.T) {
	a := NewArray[int]()
	alias := a
	a.Set(0, 9)
	a.Set(1, 0)
	a.SetUndefined(2)
	a.ResizeValid(4)
	if !a.Has(2) || a.Has(3) {
		t.Fatal("present undefined and hole conflated")
	}
	for _, want := range []struct {
		value int
		ok    bool
		size  float64
	}{
		{0, false, 3},
		{0, false, 2},
		{0, true, 1},
		{9, true, 0},
		{0, false, 0},
	} {
		value, ok := a.PopTyped()
		if value != want.value || ok != want.ok || alias.Length() != want.size || alias.Has(want.size) {
			t.Fatalf("pop got (%v, %v) at length %v; expected %+v",
				value, ok, alias.Length(), want)
		}
	}
}
