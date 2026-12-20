package core

import "testing"

func TestArrayBuilderEndSeparatesIndexFromMaxLengthProperty(t *testing.T) {
	a := NewArray[int]()
	a.SetBuilderEnd(0, 10)
	if a.Length() != 1 || a.GetPresent(0) != 10 {
		t.Fatal("canonical append did not grow the array")
	}
	const max = 4294967295.0
	a.ResizeValid(max)
	a.SetBuilderEnd(max, 20)
	a.SetBuilderEnd(max, 21)
	if a.Length() != max || a.State(max) != 0 || !a.Has(max) || a.overflow[uint64(max)] != 21 {
		t.Fatal("non-index property was lost, became a canonical slot or resized the array")
	}
	if a.State(max-1) != 0 || a.GetPresent(0) != 10 {
		t.Fatal("numeric property store changed canonical slots")
	}
}
