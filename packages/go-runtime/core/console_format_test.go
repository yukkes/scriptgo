package core

import (
	"math"
	"strings"
	"testing"
)

func TestPrimitiveNodeFormat(t *testing.T) {
	negZero := Number(math.Copysign(0, -1))
	str := func(s string) Val { return TextValue(asciiText(s)) }
	cases := []struct {
		head string
		args []Val
		want string
	}{
		{"%s %d %i %f %j %o %O %c %%", []Val{negZero, str("0x20"), str("  -0x10 rest"), str("1.25x"), Undefined(), str("q'\x0b"), str("q"), str("css")}, "-0 32 -16 1.25 undefined \"q'\\x0B\" 'q'  %"},
		{"%%%s %% %q", []Val{Boolean(true), Number(math.Inf(1))}, "%true % %q Infinity"},
		{"%s %j %d", []Val{Undefined(), Number(math.NaN()), Null()}, "undefined null 0"},
		{"%d %d %d %i %f", []Val{str("0b10"), str("+0x20"), str(" -0 "), negZero, negZero}, "2 NaN -0 0 0"},
		{"%j %j %c", []Val{str("a\n"), negZero, str("style")}, "\"a\\n\" 0 "},
		{"%%", nil, "%%"},
		{"%%", []Val{Null()}, "% null"},
		{"%s %s %%", []Val{str("one")}, "one %s %"},
		{"%o", []Val{str(strings.Repeat("a", 80) + "\nb")}, "'" + strings.Repeat("a", 80) + "\\n' +\n  'b'"},
		{"%O", []Val{str(strings.Repeat("b", 10001))}, "'" + strings.Repeat("b", 10000) + "'... 1 more character"},
	}
	for _, x := range cases {
		if got := FormatPrimitiveConsole(asciiText(x.head), x.args...); got != asciiText(x.want) {
			t.Errorf("format %q: got %q, want %q", x.head, got.UTF8(), x.want)
		}
	}
	const lone = Text("\xd8\x00")
	if got := FormatPrimitiveConsole(asciiText("%o %s"), TextValue(lone), TextValue(lone)); got != asciiText("'\\ud800' ")+lone {
		t.Errorf("did not preserve abrupt UTF-16 boundary: %q", got.UTF8())
	}
}
