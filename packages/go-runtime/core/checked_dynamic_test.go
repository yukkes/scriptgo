package core

import (
	"bytes"
	"math"
	"testing"
)

func TestCheckedDynamicKeepsPrimitivesAndBoxedErrorIdentity(t *testing.T) {
	path := asciiText("$")
	n := math.Copysign(0, -1)
	if got, ex := CheckedDynamicNumber(Number(n), path); ex != nil || !math.Signbit(got) {
		t.Fatalf("checked number lost signed zero: %v %v", got, ex)
	}
	if got, ex := CheckedDynamicBoolean(Boolean(false), path); ex != nil || got {
		t.Fatalf("checked false: %v %v", got, ex)
	}
	lone := Text("\xd8\x00")
	if got, ex := CheckedDynamicText(TextValue(lone), path); ex != nil || got != lone {
		t.Fatalf("checked text lost UTF-16: %x %v", got, ex)
	}
	original := NewTypeErrorMessage(asciiText("original"))
	boxed := ErrorValue(original)
	if got, ex := CheckedDynamicError(boxed, ErrorClassError, path); ex != nil || got != original {
		t.Fatalf("error cast reconstructed the original identity: %v %v", got, ex)
	}
	if DynamicTypeOf(boxed).UTF8() != "object" || DynamicTypeOf(Null()).UTF8() != "object" || DynamicTypeOf(Undefined()).UTF8() != "undefined" {
		t.Fatal("incorrect JS typeof scalar or standard Error")
	}
}

func TestCheckedDynamicRejectsWithoutCoercionAndThrowsStandardTypeError(t *testing.T) {
	if _, ex := CheckedDynamicNumber(TextValue(asciiText("12")), asciiText("$.count")); !IsCaughtError(ex, ErrorClassTypeError) || ex.Value.NarrowError().Message().UTF8() != "expected number at $.count, got string" {
		t.Fatalf("wrong checked number failure: %v", ex)
	}
	if _, ex := CheckedDynamicBoolean(Null(), asciiText("$[4]")); !IsCaughtError(ex, ErrorClassTypeError) || ex.Value.NarrowError().Message().UTF8() != "expected boolean at $[4], got null" {
		t.Fatalf("wrong checked boolean failure: %v", ex)
	}
	if _, ex := CheckedDynamicText(Undefined(), asciiText("$")); !IsCaughtError(ex, ErrorClassTypeError) || ex.Value.NarrowError().Message().UTF8() != "expected string at $, got undefined" {
		t.Fatalf("wrong checked string failure: %v", ex)
	}
	if _, ex := CheckedDynamicError(TextValue(asciiText("Error")), ErrorClassError, asciiText("$")); !IsCaughtError(ex, ErrorClassTypeError) || ex.Value.NarrowError().Message().UTF8() != "expected Error at $, got string" {
		t.Fatalf("wrong checked error failure: %v", ex)
	}
}

func TestCheckedEntryReportsScriptCUncaughtLine(t *testing.T) {
	values := []struct {
		thrown *Thrown
		expect string
	}{
		{ThrowNumber(math.Copysign(0, -1)), "Uncaught 0\n"},
		{ThrowValue(Null()), "Uncaught null\n"},
		{ThrowValue(Undefined()), "Uncaught undefined\n"},
		{ThrowValue(ErrorValue(NewTypeErrorMessage(asciiText("original")))), "Uncaught TypeError: original\n"},
	}
	for _, item := range values {
		var out bytes.Buffer
		if err := WriteProgramException(&out, item.thrown); err != nil || out.String() != item.expect {
			t.Errorf("entry output %q, want %q (%v)", &out, item.expect, err)
		}
	}
}
