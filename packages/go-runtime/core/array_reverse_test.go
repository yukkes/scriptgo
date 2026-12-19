package core

import "testing"

func TestReverseKeepsSparseSlotsAndArrayIdentity(t *testing.T) {
	a := NewArray[int]()
	a.ResizeValid(4294967295)
	a.Set(0, 24)
	a.SetUndefined(3)
	a.Set(4294967294, 42)
	if a.Reverse() != a || a.Length() != 4294967295 ||
		a.GetPresent(0) != 42 || a.GetPresent(4294967294) != 24 ||
		a.State(4294967291) != 2 || a.State(3) != 0 || a.State(2) != 0 {
		t.Fatalf("unexpected sparse reversal: %+v", a)
	}
	a.Reverse()
	if a.GetPresent(0) != 24 || a.GetPresent(4294967294) != 42 ||
		a.State(3) != 2 || a.State(4294967291) != 0 {
		t.Fatalf("unexpected sparse double reversal: %+v", a)
	}
}

func TestReverseDenseAndEmpty(t *testing.T) {
	dense := ArrayFromDense([]int{1, 2, 3, 4, 5})
	dense.SetUndefined(0)
	original := dense.slots
	if dense.Reverse() != dense || dense.slots[0].value != 5 || dense.State(4) != 2 ||
		dense.GetPresent(2) != 3 || dense.GetPresent(1) != 4 || dense.GetPresent(3) != 2 {
		t.Fatal("dense reverse did not swap the present slots")
	}
	original[2] = arraySlot[int]{value: 9}
	if dense.GetPresent(2) != 9 {
		t.Fatal("dense reverse allocated replacement storage")
	}
	empty := NewArray[bool]()
	if empty.Reverse() != empty || empty.Length() != 0 || empty.slots != nil {
		t.Fatal("empty reverse changed storage or identity")
	}
}
