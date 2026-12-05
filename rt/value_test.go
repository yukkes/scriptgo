package rt

import "testing"

func TestStrEqAndBoolEq(t *testing.T) {
	if !StrEq("q", "q") {
		t.Fatal("StrEq plain match failed")
	}
	if StrEq("a", "q") {
		t.Fatal("StrEq plain mismatch failed")
	}
	if !StrEq(Some("q"), "q") {
		t.Fatal("StrEq boxed Opt[string] match failed")
	}
	if StrEq(Opt[string]{}, "") {
		t.Fatal("StrEq absent Opt[string] should not equal empty string")
	}
	if StrEq(Undefined, "undefined") || StrEq(Null, "null") {
		t.Fatal("StrEq nullish should be false")
	}

	if !BoolEq(true, true) || BoolEq(false, true) {
		t.Fatal("BoolEq plain failed")
	}
	if !BoolEq(Some(true), true) {
		t.Fatal("BoolEq boxed Opt[bool] match failed")
	}
	if BoolEq(Opt[bool]{}, false) {
		t.Fatal("BoolEq absent Opt[bool] should not equal false")
	}
}

func TestIsNullishFastPath(t *testing.T) {
	var nilObj *Object
	if !IsNullish(nil) || !IsNullish(Undefined) || !IsNullish(Null) || !IsNullish(nilObj) || !IsNullish(Opt[string]{}) {
		t.Fatal("IsNullish expected true for nullish values")
	}
	if IsNullish("") || IsNullish(0.0) || IsNullish(false) || IsNullish(NewObject()) || IsNullish(Some("")) {
		t.Fatal("IsNullish expected false for non-nullish values")
	}
}
