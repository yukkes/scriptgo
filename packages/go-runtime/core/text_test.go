package core

import (
	"math"
	"strings"
	"testing"
)

func TestTextUsesUTF16CodeUnits(t *testing.T) {
	hi := Text("\xd8\x3d")
	lo := Text("\xde\x00")
	s := hi + lo
	if s.Length() != 2 || s.CharAt(math.NaN()) != hi || s.CharAt(1.7) != lo ||
		s.CharCodeAt(0) != 0xd83d || !math.IsNaN(s.CharCodeAt(2)) || s.CharAt(-1) != "" {
		t.Fatal("UTF-16 string access mismatch")
	}
	if s.UTF8() != "😀" || hi.UTF8() != "�" || lo.UTF8() != "�" {
		t.Fatal("host projection changed the surrogate handling")
	}
	if !(Text("\xd8\x00\xdc\x00") < Text("\xe0\x00")) {
		t.Fatal("lexical UTF-16 order was not preserved")
	}
	var b strings.Builder
	if err := ConsoleText(&b, hi); err != nil || b.String() != "�\n" {
		t.Fatalf("ConsoleText got %q, %v", b.String(), err)
	}
	if NumberText(math.Copysign(0, -1)).UTF8() != "0" || BooleanText(false).UTF8() != "false" ||
		BooleanText(true).UTF8() != "true" {
		t.Fatal("scalar conversion mismatch")
	}
}
