package core

import "testing"

func TestAppendDenseSpreadRetainsElementIdentityAndOrder(t *testing.T) {
	left, right := 3, 4
	out := ArrayFromDense([]*int{&left})
	src := ArrayFromDense([]*int{&right, &left})
	if err := out.AppendDenseSpread(src); err != nil {
		t.Fatalf("ordinary spread failed: %+v", err)
	}
	if out.Length() != 3 || out.GetPresent(0) != &left || out.GetPresent(1) != &right || out.GetPresent(2) != &left || src.Length() != 2 {
		t.Fatal("spread changed order, identity or source")
	}
}

func TestAppendDenseSpreadRejectsOverflowBeforeBuildingAnySlot(t *testing.T) {
	out := NewArray[float64]()
	out.ResizeValid(4294967295)
	err := out.AppendDenseSpread(ArrayFromDense([]float64{7}))
	if err == nil || err.Value.NarrowError().Name() != asciiText("RangeError") || out.Length() != 4294967295 || out.Has(4294967295) {
		t.Fatal("invalid fresh literal spread must report RangeError without adding overflow properties")
	}
}
