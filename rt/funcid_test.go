package rt

import "testing"

func TestSameFunc(t *testing.T) {
	mk := func(n int) func() int { return func() int { return n } }
	a, b := mk(1), mk(2)
	var va, va2, vb Value = a, a, b
	if !SameFunc(va, va2) || !StrictEquals(va, va2) {
		t.Fatal("same closure must be identical")
	}
	if SameFunc(va, vb) || StrictEquals(va, vb) {
		t.Fatal("distinct closures of one literal must differ")
	}
	if StrictEquals(va, "x") {
		t.Fatal("func vs string")
	}
}
