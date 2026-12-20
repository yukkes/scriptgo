package core

import (
	"slices"
	"testing"
)

func TestMapArrayPresentKeepsCapturedLengthAndObservesLiveSlots(t *testing.T) {
	a := NewArray[int]()
	a.Set(0, 10)
	a.Set(2, 30)
	a.Set(3, 40)
	a.ResizeValid(6)
	var seen []float64
	got, thrown := MapArrayPresentChecked(a, func(value int, index float64, array *Array[int]) (int, *Thrown) {
		seen = append(seen, index)
		if array != a {
			t.Fatalf("callback receiver identity changed")
		}
		if index == 0 {
			array.Set(1, 20)
			array.Delete(2)
			array.ResizeValid(4)
			array.Set(6, 70)
		}
		return value * 2, nil
	})
	if thrown != nil || got.Length() != 6 || !slices.Equal(seen, []float64{0, 1, 3}) {
		t.Fatalf("incorrect map visits=%v result=%v err=%v", seen, got, thrown)
	}
	if got.Has(2) || got.Has(4) || got.Has(5) || got.Has(6) || got.GetPresent(0) != 20 ||
		got.GetPresent(1) != 40 || got.GetPresent(3) != 80 || a.Length() != 7 {
		t.Fatalf("wrong sparse result or callback effects: %v, %v", got, a)
	}
}

func TestMapArrayPresentPropagatesTheSameThrowAndStops(t *testing.T) {
	toss := ThrowError(NewRangeErrorMessage(asciiText("map stopped")))
	calls := 0
	got, thrown := MapArrayPresentChecked(ArrayFromDense([]int{1, 2, 3}), func(v int, _ float64, _ *Array[int]) (Text, *Thrown) {
		calls++
		if v == 2 {
			return "", toss
		}
		return asciiText("ok"), nil
	})
	if got != nil || thrown != toss || calls != 2 {
		t.Fatalf("result=%v thrown=%v calls=%d", got, thrown, calls)
	}
}
