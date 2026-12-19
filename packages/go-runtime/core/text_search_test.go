package core

import (
	"math"
	"testing"
)

func TestUTF16SearchAndRanges(t *testing.T) {
	// The byte sequence 01 02 exists at an odd index, but the unit 0102
	// occurs only when actually appended as a separate code unit.
	prefix := Text("\x00\x01\x02\x00")
	needle := Text("\x01\x02")
	combined := prefix + needle
	if prefix.IndexOf(needle, 0) != -1 || prefix.Includes(needle, 0) ||
		combined.IndexOf(needle, math.NaN()) != 2 || !combined.StartsWith(needle, 2) ||
		!combined.EndsWith(needle, 3) || combined.EndsWith(needle, 2) {
		t.Fatal("substring search ignored UTF-16 alignment or bounds")
	}
	s := asciiText("abc")
	if s.Slice(-2, math.Inf(1)).UTF8() != "bc" ||
		s.Slice(2, 1) != "" ||
		s.Substring(2, -1).UTF8() != "ab" ||
		s.Substring(math.NaN(), math.Inf(1)) != s ||
		s.IndexOf("", math.Inf(1)) != 3 ||
		s.IndexOf(asciiText("a"), math.Inf(-1)) != 0 {
		t.Fatal("UTF-16 range conversion mismatch")
	}
}
