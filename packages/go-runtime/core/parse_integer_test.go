package core

import (
	"math"
	"runtime"
	"strings"
	"testing"
)

func TestIntegerPrefix(t *testing.T) {
	tests := []struct {
		text  Text
		radix float64
		want  float64
	}{
		{Text("\xfe\xff\x20\x28") + asciiText("-0X10"), math.NaN(), -16},
		{asciiText("  +0X10!"), 16, 16},
		{asciiText("0X10"), 10, 0},
		{asciiText("0b10"), 0, 0},
		{asciiText("  -0x000"), 16, math.Copysign(0, -1)},
		{asciiText("-00x"), 8, math.Copysign(0, -1)},
		{asciiText("-0x"), 16, math.NaN()},
		{asciiText("z"), 36, 35},
		{asciiText("ff"), 4294967312, 255},
		{asciiText("ff"), 37, math.NaN()},
		{asciiText("2.4"), 2, math.NaN()},
		{asciiText("11.4"), 2.5, 3},
		{asciiText("42") + Text("\xd8\x00") + asciiText("9"), math.Inf(-1), 42},
		{asciiText("9007199254740993"), 0, 9007199254740992},
		{asciiText("1" + strings.Repeat("0", 307)), 10, 1e307},
		{asciiText("1" + strings.Repeat("0", 309)), 10, math.Inf(1)},
		{asciiText("-" + strings.Repeat("1", 1025)), 2, math.Inf(-1)},
		{asciiText("1" + strings.Repeat("0", 1023)), 2, math.Ldexp(1, 1023)},
		{asciiText(strings.Repeat("f", 256)), 16, math.Inf(1)},
		{asciiText("fffffffffffffc00" + strings.Repeat("0", 240)), 16, math.Inf(1)},
		{asciiText("fffffffffffffbff" + strings.Repeat("f", 240)), 16, math.MaxFloat64},
	}
	for _, tc := range tests {
		got := ParseIntPrefix(tc.text, tc.radix)
		if !(math.IsNaN(tc.want) && math.IsNaN(got)) && math.Float64bits(got) != math.Float64bits(tc.want) {
			t.Errorf("parseInt(%q,%g) = %016x, want %016x", tc.text.UTF8(), tc.radix, math.Float64bits(got), math.Float64bits(tc.want))
		}
	}
}

func TestIntegerPrefixNativeApproximation(t *testing.T) {
	// The upstream architecture-specific Node fixture distinguishes
	// multiply-and-add rounded separately from the ARM fused operation.
	want := 1.9896986116031807e24
	switch runtime.GOARCH {
	case "amd64":
	case "arm64":
		want = 1.9896986116031812e24
	default:
		t.Skip("no pinned Node generic-radix value for " + runtime.GOARCH)
	}
	got := ParseIntPrefix(asciiText("9007199254740993"), 36)
	if math.Float64bits(got) != math.Float64bits(want) {
		t.Errorf("parseInt approximated to %.17g, want %.17g", got, want)
	}
}
