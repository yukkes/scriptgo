package core

import (
	"math"
	"strings"
	"testing"
)

func TestCheckedArrayJoinOwnSlotsAndSparseEmptySeparator(t *testing.T) {
	a := NewArray[float64]()
	a.Set(0, 1)
	a.SetUndefined(2)
	a.Set(3, math.Copysign(0, -1))
	got, thrown := JoinNumberArrayChecked(a, asciiText("|"))
	if got != asciiText("1|||0") || thrown != nil || a.Has(1) || !a.Has(2) {
		t.Fatalf("join=%q throw=%v hole=%v own undefined=%v", got.UTF8(), thrown, a.Has(1), a.Has(2))
	}

	b := NewArray[Text]()
	b.Set(4294967294, asciiText("tail"))
	b.Set(0, asciiText("first"))
	if got, thrown := JoinTextArrayChecked(b, ""); got != asciiText("firsttail") || thrown != nil {
		t.Fatalf("sparse join=%q throw=%v", got.UTF8(), thrown)
	}
	if _, thrown := JoinTextArrayChecked(b, asciiText("|")); thrown == nil || thrown.Value.NarrowError().Name() != asciiText("RangeError") {
		t.Fatalf("huge sparse join must raise a JavaScript RangeError, got %v", thrown)
	}
}

func TestCheckedArrayJoinCountsUTF16Units(t *testing.T) {
	a := NewArray[Text]()
	supplementary := Text("\xd8\x3d\xde\x00")
	lone := Text("\xd8\x00")
	a.Set(0, supplementary)
	a.Set(2, lone)
	identity := func(s Text) Text { return s }
	if got, thrown := joinArrayChecked(a, asciiText("|"), 5, identity); got != supplementary+asciiText("||")+lone || thrown != nil {
		t.Fatalf("UTF-16 join raw=%x throw=%v", string(got), thrown)
	}
	if _, thrown := joinArrayChecked(a, asciiText("|"), 4, identity); thrown == nil || thrown.Value.NarrowError().Message() != asciiText("Invalid string length") {
		t.Fatalf("over-limit join=%v", thrown)
	}
	if _, thrown := JoinBooleanArrayChecked(nil, asciiText(",")); thrown == nil || thrown.Value.NarrowError().Name() != asciiText("TypeError") {
		t.Fatalf("missing array must raise a JavaScript TypeError, got %v", thrown)
	}
	b := NewArray[bool]()
	b.Set(0, false)
	b.Set(1, true)
	if got, thrown := JoinBooleanArrayChecked(b, asciiText(":")); got != asciiText("false:true") || thrown != nil {
		t.Fatalf("bool join=%q throw=%v", got.UTF8(), thrown)
	}
}

func TestCheckedResizePreservesAliasAndAtomicRangeError(t *testing.T) {
	a := NewArray[Text]()
	a.Set(3, asciiText("x"))
	a.SetUndefined(1)
	alias := a
	for _, invalid := range []float64{-1, 3.5, 4294967296, math.NaN(), math.Inf(1)} {
		thrown := a.ResizeChecked(invalid)
		if thrown == nil || thrown.Value.NarrowError().Name() != asciiText("RangeError") || alias.Length() != 4 || !alias.Has(3) {
			t.Fatalf("invalid resize of %g changed length/slots: alias length=%g throw=%v", invalid, alias.Length(), thrown)
		}
	}
	if thrown := a.ResizeChecked(2); thrown != nil || alias.Length() != 2 || alias.Has(3) || !alias.Has(1) {
		t.Fatalf("valid shrink didn't preserve exact alias/own slots: %g %v", alias.Length(), thrown)
	}
}

func TestCheckedPushPreservesWritesOnInvalidFinalLength(t *testing.T) {
	a := NewArray[Text]()
	a.ResizeValid(4294967294)
	alias := a
	_, thrown := a.PushChecked(asciiText("last index"), asciiText("ordinary key"), asciiText("another key"))
	if thrown == nil || thrown.Value.NarrowError().Name() != asciiText("RangeError") {
		t.Fatalf("invalid final length must throw RangeError: %v", thrown)
	}
	if alias.Length() != 4294967295 || alias.GetPresent(4294967294) != asciiText("last index") ||
		!alias.Has(4294967295) || !alias.Has(4294967296) {
		t.Fatalf("lost writes when final array length failed: length=%g", alias.Length())
	}
	alias.ResizeValid(0)
	if alias.Has(4294967294) || !alias.Has(4294967295) {
		t.Fatal("length shrink deleted a non-index property or kept an array index")
	}
	alias.Delete(4294967295)
	if alias.Has(4294967295) || !alias.Has(4294967296) {
		t.Fatal("non-index property delete did not preserve exact own keys")
	}
}

func TestCheckedArrayUncaughtWriterKeepsErrorKind(t *testing.T) {
	a := NewArray[Text]()
	var stderr strings.Builder
	if err := WriteUncaught(&stderr, a.ResizeChecked(-1)); err != nil {
		t.Fatal(err)
	}
	if got := stderr.String(); got != "RangeError: Invalid array length\n" {
		t.Fatalf("unexpected uncaught line %q", got)
	}
}
