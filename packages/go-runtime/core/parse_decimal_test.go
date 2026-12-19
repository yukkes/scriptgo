package core

import (
	"math"
	"strings"
	"testing"
)

func TestDecimalPrefix(t *testing.T) {
	tests := []struct {
		text Text
		want float64
	}{
		{asciiText(" .5e1left"), 5},
		{asciiText("2e+"), 2},
		{asciiText("0x40"), 0},
		{asciiText("5_8"), 5},
		{asciiText("1..4"), 1},
		{asciiText("Infinity!"), math.Inf(1)},
		{asciiText("-Infinity!"), math.Inf(-1)},
		{asciiText("+9e999"), math.Inf(1)},
		{asciiText("-0e+999"), math.Copysign(0, -1)},
		{asciiText("-2.4703282292062327e-324"), math.Copysign(0, -1)},
		{asciiText("2.4703282292062328e-324"), math.SmallestNonzeroFloat64},
		{asciiText("1.7976931348623158e308"), math.MaxFloat64},
		{asciiText("9007199254740993"), 9007199254740992},
		{asciiText("1.00000000000000011102230246251565404236316680908203125"), 1},
		{asciiText("1.00000000000000011102230246251565404236316680908203126"), math.Nextafter(1, 2)},
		{asciiText("0." + strings.Repeat("0", 79) + "3e80"), 3},
		{Text("\xfe\xff\x20\x28") + asciiText("-.7tail"), -.7},
		{asciiText("+12") + Text("\xd8\x00") + asciiText("9e22"), 12},
		{"", math.NaN()},
		{asciiText(".e4"), math.NaN()},
		{asciiText("inf"), math.NaN()},
		{Text("\x00\x85") + asciiText("3"), math.NaN()},
		{Text("\xd8\x00") + asciiText("-4"), math.NaN()},
	}
	for _, tc := range tests {
		got := ParseFloatPrefix(tc.text)
		if !(math.IsNaN(tc.want) && math.IsNaN(got)) && math.Float64bits(got) != math.Float64bits(tc.want) {
			t.Errorf("parseFloat(%q) = %016x, want %016x", tc.text.UTF8(), math.Float64bits(got), math.Float64bits(tc.want))
		}
	}
}
