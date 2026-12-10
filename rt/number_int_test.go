package rt

import (
	"math"
	"testing"
)

func TestNumberToStringIntegers(t *testing.T) {
	for x, want := range map[float64]string{
		1: "1", 7: "7", 42: "42", 100: "100", 123456789: "123456789",
		999999999999999: "999999999999999", 1e15: "1000000000000000", 1e21: "1e+21",
		9007199254740992: "9007199254740992", -5: "-5", 0.5: "0.5", 1e-7: "1e-7",
	} {
		if got := NumberToString(x); got != want {
			t.Errorf("NumberToString(%v) = %q, want %q", x, got, want)
		}
	}
}

func TestToInt32AndOpt(t *testing.T) {
	cases := []struct {
		in   float64
		want int32
	}{
		{0, 0},
		{-0.0, 0},
		{1.9, 1},
		{-1.9, -1},
		{2147483647, 2147483647},
		{-2147483648, -2147483648},
		{2147483648, -2147483648},  // 1<<31 unsigned high bit
		{4294967295, -1},           // 0xffffffff
		{4294967296, 0},            // 2^32
		{-2147483649, 2147483647},  // -2^31 - 1
		{math.NaN(), 0},
		{math.Inf(1), 0},
		{math.Inf(-1), 0},
	}
	for _, tc := range cases {
		if got := ToInt32(tc.in); got != tc.want {
			t.Errorf("ToInt32(%v) = %d, want %d", tc.in, got, tc.want)
		}
		if got := OptToInt32(Some(tc.in)); got != tc.want {
			t.Errorf("OptToInt32(Some(%v)) = %d, want %d", tc.in, got, tc.want)
		}
		if got := OptToUint32(Some(tc.in)); got != uint32(tc.want) {
			t.Errorf("OptToUint32(Some(%v)) = %d, want %d", tc.in, got, uint32(tc.want))
		}
	}
	if got := OptToInt32(None[float64]()); got != 0 {
		t.Errorf("OptToInt32(None) = %d, want 0", got)
	}
	if got := OptToUint32(None[float64]()); got != 0 {
		t.Errorf("OptToUint32(None) = %d, want 0", got)
	}
}
