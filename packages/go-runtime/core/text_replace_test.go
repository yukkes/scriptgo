package core

import "testing"

func TestReplaceLiteralUTF16AndSubstitution(t *testing.T) {
	for _, tc := range []struct {
		text, needle, replacement, want Text
	}{
		{asciiText("abcabc"), asciiText("ab"), asciiText("X"), asciiText("Xcabc")},
		{asciiText("unchanged"), asciiText("x"), asciiText("$$"), asciiText("unchanged")},
		{asciiText("abc"), "", asciiText("$&-$'"), asciiText("-abcabc")},
		{asciiText("left-M-right"), asciiText("M"), asciiText("[$$][$&][$`][$'][$1][$<name>]"), asciiText("left-[$][M][left-][-right][$1][$<name>]-right")},
		{Text("\xd8\x3d\xde\x00"), Text("\xd8\x3d"), asciiText("!"), Text("\x00!\xde\x00")},
		{Text("\x41\x42\x43\x44\x42\x43"), Text("\x42\x43"), asciiText("!"), Text("\x41\x42\x43\x44\x00!")},
	} {
		if got := tc.text.ReplaceLiteral(tc.needle, tc.replacement); got != tc.want {
			t.Errorf("replace(%x,%x,%x)=%x; want %x", tc.text, tc.needle, tc.replacement, got, tc.want)
		}
	}
}
