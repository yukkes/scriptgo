package core

import "math"

func NaN() float64          { return math.NaN() }
func Infinity() float64     { return math.Inf(1) }
func NegativeZero() float64 { return math.Copysign(0, -1) }

func NumberTruth(n float64) bool { return n != 0 && !math.IsNaN(n) }

func Remainder(a, b float64) float64 { return math.Mod(a, b) }

// Exponentiate uses ECMAScript's special values instead of IEEE pow's
// exceptions for base 1 and for the infinite-exponent, unit-magnitude case.
// The ordinary finite result is implementation-approximated.
func Exponentiate(base, exponent float64) float64 {
	if math.IsNaN(exponent) || (math.Abs(base) == 1 && math.IsInf(exponent, 0)) {
		return math.NaN()
	}
	return math.Pow(base, exponent)
}

func Maximum(a, b float64) float64 {
	// Go gives an infinite extremum priority over NaN; JavaScript does not.
	if math.IsNaN(a) || math.IsNaN(b) {
		return math.NaN()
	}
	return math.Max(a, b)
}

func Minimum(a, b float64) float64 {
	if math.IsNaN(a) || math.IsNaN(b) {
		return math.NaN()
	}
	return math.Min(a, b)
}

func NumberSameValue(a, b float64) bool {
	if a == 0 && b == 0 {
		return math.Signbit(a) == math.Signbit(b)
	}
	return a == b || (math.IsNaN(a) && math.IsNaN(b))
}

func NumberIsSafeInteger(n float64) bool {
	return math.Abs(n) <= 9007199254740991 && math.Trunc(n) == n
}

// uint32FromNumber implements ECMAScript ToUint32. In range, Go truncates
// the fraction toward zero and drops the high bits in the modulo conversion.
func uint32FromNumber(n float64) uint32 {
	if n >= -0x1p63 && n < 0x1p63 {
		return uint32(int64(n))
	}
	return uint32FromLargeNumber(n)
}

func uint32FromLargeNumber(n float64) uint32 {
	// This path receives |n| >= 2^63 and non-finite values. At 2^84 the
	// binary64 step is 2^32, so every representable integer is zero modulo
	// 2^32. NaN and infinities also have an exponent above this limit.
	const mantissaBits = 52
	const bias = 1023
	bits := math.Float64bits(n)
	exponent := int(bits>>mantissaBits&0x7ff) - bias
	if exponent >= mantissaBits+32 {
		return 0
	}
	// The implicit leading bit is already above the lower 32 bits.
	low := uint32(bits) << uint(exponent-mantissaBits)
	if bits>>63 != 0 {
		return -low
	}
	return low
}

// Uint32Bits converts a Number to the raw 32-bit bitwise representation.
func Uint32Bits(n float64) uint32 { return uint32FromNumber(n) }

// Uint32Literal delays constant evaluation until optimization: Go rejects
// compile-time overflowing constants that a runtime uint32 shift wraps.
func Uint32Literal(n uint32) uint32 { return n }

func BitAnd(a, b float64) float64 {
	return float64(int32(uint32FromNumber(a) & uint32FromNumber(b)))
}
func BitOr(a, b float64) float64 {
	return float64(int32(uint32FromNumber(a) | uint32FromNumber(b)))
}
func BitXor(a, b float64) float64 {
	return float64(int32(uint32FromNumber(a) ^ uint32FromNumber(b)))
}
func BitNot(a float64) float64 { return float64(int32(^uint32FromNumber(a))) }
func ShiftLeft(a, b float64) float64 {
	return float64(int32(uint32FromNumber(a) << (uint32FromNumber(b) & 31)))
}
func ShiftRight(a, b float64) float64 {
	return float64(int32(uint32FromNumber(a)) >> (uint32FromNumber(b) & 31))
}
func ShiftRightUnsigned(a, b float64) float64 {
	return float64(uint32FromNumber(a) >> (uint32FromNumber(b) & 31))
}

func NumberIsNaN(n float64) bool { return math.IsNaN(n) }
func Truncate(n float64) float64 { return math.Trunc(n) }
