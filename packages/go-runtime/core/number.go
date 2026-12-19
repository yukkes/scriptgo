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

// uint32FromNumber implements ECMAScript ToUint32. Reduce the truncated
// magnitude before converting: Go's out-of-range float-to-int conversion
// is implementation-specific. Reapply the sign in the modulo-2^32 ring.
func uint32FromNumber(n float64) uint32 {
	if n == 0 || math.IsNaN(n) || math.IsInf(n, 0) {
		return 0
	}
	a := uint32(math.Mod(math.Trunc(math.Abs(n)), 0x1p32))
	if n < 0 {
		return -a
	}
	return a
}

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
