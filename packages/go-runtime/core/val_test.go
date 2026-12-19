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

func TestThrownErrorIdentity(t *testing.T) {
	empty, withEmptyMessage := NewError(), NewErrorMessage("")
	if empty == withEmptyMessage || empty.HasName() || empty.HasMessage() || !withEmptyMessage.HasMessage() {
		t.Fatal("Error constructor lost own property presence or object identity")
	}
	original := NewErrorMessage(asciiText("ouch"))
	thrown := ThrowError(original)
	if thrown.Dynamic || thrown.Value.NarrowError() != original || !thrown.Value.Truthy() ||
		!ScalarEqual(thrown.Value, ErrorValue(original)) ||
		ScalarEqual(thrown.Value, ErrorValue(NewErrorMessage(asciiText("ouch")))) ||
		original.Name().UTF8() != "Error" || original.Message().UTF8() != "ouch" {
		t.Fatal("wrong Error payload, identity, or properties")
	}
}

var scalarResult bool

func BenchmarkScalarValEquality(b *testing.B) {
	for i := 0; i < b.N; i++ {
		scalarResult = ScalarEqual(Number(float64(i)), Number(float64(i+1)))
	}
}
