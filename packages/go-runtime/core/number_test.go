package core

import (
	"math"
	"testing"
)

func TestNumberConversions(t *testing.T) {
	for _, c := range []struct {
		number float64
		want   uint32
	}{
		{math.NaN(), 0},
		{math.Inf(-1), 0},
		{math.Copysign(0, -1), 0},
		{-0.99, 0},
		{-1.9, 4294967295},
		{-4294967297, 4294967295},
		{4294967297, 1},
		{9007199254740991, 4294967295},
		{math.Nextafter(-0x1p63, math.Inf(-1)), 0xfffff800},
		{-0x1p63, 0},
		{math.Nextafter(-0x1p63, 0), 1024},
		{math.Nextafter(0x1p63, 0), 0xfffffc00},
		{0x1p63, 0},
		{math.Nextafter(0x1p63, math.Inf(1)), 2048},
		{math.Nextafter(0x1p84, 0), 0x80000000},
		{0x1p84, 0},
		{-0x1p84, 0},
		{math.Inf(1), 0},
		{math.MaxFloat64, 0},
	} {
		if got := uint32FromNumber(c.number); got != c.want {
			t.Errorf("ToUint32(%v) = %d, want %d", c.number, got, c.want)
		}
	}
	if NumberTruth(NaN()) || NumberTruth(NegativeZero()) || !NumberTruth(Infinity()) {
		t.Fatal("number truthiness mismatch")
	}
	if !math.Signbit(Remainder(-4, 2)) || !math.IsNaN(Remainder(1, 0)) {
		t.Fatal("remainder sign or NaN mismatch")
	}
}

func TestBitOperations(t *testing.T) {
	for _, c := range []struct {
		name string
		got  float64
		want float64
	}{
		{"and", BitAnd(-1, 0x80000000), -2147483648},
		{"or", BitOr(0x100000001, 2), 3},
		{"xor", BitXor(-1, 0x7fffffff), -2147483648},
		{"not", BitNot(0), -1},
		{"shl", ShiftLeft(1, -1), -2147483648},
		{"shr", ShiftRight(-2, 33), -1},
		{"ushr", ShiftRightUnsigned(-1, 32), 4294967295},
	} {
		if c.got != c.want {
			t.Errorf("%s got %v, want %v", c.name, c.got, c.want)
		}
	}
}

func TestExponentiate(t *testing.T) {
	negativeZero, infinity, nan := NegativeZero(), Infinity(), NaN()
	for _, c := range []struct{ base, exponent, want float64 }{
		{1, nan, nan},
		{1, infinity, nan},
		{-1, -infinity, nan},
		{nan, negativeZero, 1},
		{nan, 1, nan},
		{negativeZero, 3, negativeZero},
		{negativeZero, -3, -infinity},
		{negativeZero, 2, 0},
		{-infinity, -3, negativeZero},
		{-infinity, 3, -infinity},
		{-infinity, 0.5, infinity},
		{-2, 0.5, nan},
		{2, -infinity, 0},
		{0.5, -infinity, infinity},
		{2, -3, 0.125},
		{-2, 7, -128},
		{16, 0.5, 4},
	} {
		got := Exponentiate(c.base, c.exponent)
		if math.IsNaN(c.want) && math.IsNaN(got) {
			continue
		}
		if math.Float64bits(got) != math.Float64bits(c.want) {
			t.Errorf("exponentiate(%v, %v) = %v, want %v", c.base, c.exponent, got, c.want)
		}
	}
}
