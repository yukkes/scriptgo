package core

import (
	"math"
	"testing"
)

func TestScalarValuesAndThrownUnits(t *testing.T) {
	if ScalarEqual(Null(), Undefined()) || ScalarEqual(Number(math.NaN()), Number(math.NaN())) ||
		!ScalarEqual(Number(math.Copysign(0, -1)), Number(0)) ||
		!ScalarEqual(TextValue(Text("\xd8\x00")), TextValue(Text("\xd8\x00"))) ||
		Undefined().Truthy() || Null().Truthy() || !Number(3).Truthy() ||
		!Null().Nullish() || !Undefined().Nullish() || Number(0).Nullish() {
		t.Fatal("scalar SameValue or narrowing mismatch")
	}
	if u, n := ThrowValue(Undefined()), ThrowValue(Null()); u == nil || n == nil ||
		u.Value.Tag == n.Value.Tag || !u.Dynamic || !n.Dynamic || ThrowNumber(0).Dynamic {
		t.Fatal("a thrown unit value was treated as a normal return or lost its payload kind")
	}
}

var scalarResult bool

func BenchmarkScalarValEquality(b *testing.B) {
	for i := 0; i < b.N; i++ {
		scalarResult = ScalarEqual(Number(float64(i)), Number(float64(i+1)))
	}
}
