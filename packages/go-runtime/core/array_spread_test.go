package core

import "testing"

func TestOrdinarySpreadMaterializesHolesAndRetainsReferences(t *testing.T) {
	x := 7
	src := NewArray[*int]()
	src.Set(1, &x)
	src.SetUndefined(2)
	src.ResizeValid(4)
	before := 5
	b := ArrayFromDense([]*int{&before})
	if err := b.AppendOrdinarySpread(src, asciiText("xs is not iterable")); err != nil {
		t.Fatal(err)
	}
	if b.Length() != 5 || b.State(1) != 2 || b.State(2) != 1 || b.State(3) != 2 || b.State(4) != 2 {
		t.Fatal("spread should materialize all iterator values")
	}
	if src.State(0) != 0 || src.State(2) != 2 || src.State(3) != 0 {
		t.Fatal("spread must not mutate its source")
	}
	cut, err := src.SliceNativeChecked(0, 4)
	if err != nil || cut.State(0) != 0 || cut.State(1) != 1 || cut.State(2) != 2 || cut.State(3) != 0 {
		t.Fatal("slice should preserve holes and own undefined")
	}
	*b.GetPresent(2) = 19
	if *src.GetPresent(1) != 19 || *cut.GetPresent(1) != 19 || *b.GetPresent(0) != 5 {
		t.Fatal("spread may copy array slots but must not clone their values")
	}
}

func TestOrdinarySpreadRefusesOverflowBeforeChangeAndHandlesEmpty(t *testing.T) {
	b := ArrayFromDense([]float64{9})
	b.ResizeValid(4294967295)
	if err := b.AppendOrdinarySpread(NewArray[float64](), asciiText("xs is not iterable")); err != nil {
		t.Fatal(err)
	}
	src := NewArray[float64]()
	src.ResizeValid(1)
	if err := b.AppendOrdinarySpread(src, asciiText("xs is not iterable")); err == nil ||
		b.Length() != 4294967295 || b.State(4294967294) != 0 || b.GetPresent(0) != 9 {
		t.Fatal("overflow must not append or alter existing slots")
	}
}
