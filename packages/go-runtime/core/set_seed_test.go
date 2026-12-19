package core

import (
	"math"
	"testing"
)

func TestNumberSetDenseSeedSnapshotsAndNormalizes(t *testing.T) {
	arr := ArrayFromDense([]float64{3, math.NaN(), 3, math.Copysign(0, -1), math.NaN(), 0})
	set := NumberSetFromDense(arr)
	if set.Size() != 3 || set.IterKey(0) != 3 || !math.IsNaN(set.IterKey(1)) ||
		set.IterKey(2) != 0 || math.Signbit(set.IterKey(2)) {
		t.Fatal("did not deduplicate in order using SameValueZero")
	}
	arr.Set(0, 99)
	set.Add(42)
	if set.Has(99) || arr.GetPresent(0) != 99 || arr.Length() != 6 {
		t.Fatal("set and borrowed array must not alias")
	}
}

func TestDenseSetSeedDoesNotSilentlySkipMissingSlots(t *testing.T) {
	for _, optional := range []bool{false, true} {
		arr := ArrayFromDense([]Text{asciiText("a"), asciiText("b")})
		if optional {
			arr.SetUndefined(1)
		} else {
			arr.Delete(1)
		}
		func() {
			defer func() {
				if recover() == nil {
					t.Fatalf("missing slot admitted: %v", optional)
				}
			}()
			TextSetFromDense(arr)
		}()
	}
}
