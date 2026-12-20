package core

import "testing"

func TestPinnedLocaleCollation(t *testing.T) {
	for _, tc := range []struct {
		x, y string
		want float64
	}{
		{"alpha", "bravo", -1},
		{"a", "A", -1},
		{"alpha", "Alpha", -1},
		{"a", "a\u00ad", 0},
		{"é", "e\u0301", 0},
		{"a\u0301\u0323", "a\u0323\u0301", 0},
		{"l\u00b7", "\u0140", 0},
		{"\uE000", "\U00010000", -1}, // upstream out-of-table code-point fallback
	} {
		got := LocaleCompare(TextFromUTF8([]byte(tc.x)), TextFromUTF8([]byte(tc.y)))
		if got != tc.want {
			t.Errorf("compare %q, %q = %g, want %g", tc.x, tc.y, got, tc.want)
		}
	}
}

func TestCheckedErrorClassAndIdentity(t *testing.T) {
	obj := NewTypeErrorMessage(asciiText("example"))
	thrown := ThrowError(obj)
	wantSame, err := CheckedCaughtError(thrown, ErrorClassError)
	if err != nil || wantSame != obj || !IsCaughtError(thrown, ErrorClassTypeError) {
		t.Fatal("valid typed catch changed identity")
	}
	if v, err := CheckedCaughtError(thrown, ErrorClassRangeError); v != nil || err == nil ||
		err.Value.NarrowError().Message() != asciiText("caught value is not an instance of RangeError (checked cast)") {
		t.Fatal("mismatched class did not produce the pinned catchable TypeError")
	}
}
