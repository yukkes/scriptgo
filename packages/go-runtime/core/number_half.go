package core

import "math"

func SquareRoot(n float64) float64 { return math.Sqrt(n) }

// RoundFloat16 rounds a double directly to binary16, then returns that
// value as a double. Rounding through float32 gives the wrong side of some
// ties. This preserves both zeros, infinities, and NaN.
func RoundFloat16(n float64) float64 {
	bits := math.Float64bits(n)
	const signMask = uint64(1) << 63
	const infBits = uint64(0x7ff) << 52
	sign := bits & signMask
	rawExponent := int((bits >> 52) & 0x7ff)
	if rawExponent == 0x7ff {
		return n
	}
	exponent := rawExponent - 1023
	if exponent < -25 {
		return math.Float64frombits(sign)
	}
	if exponent > 15 {
		return math.Float64frombits(sign | infBits)
	}
	const implicit = uint64(1) << 52
	significand := (bits & (implicit - 1)) | implicit
	if exponent < -14 {
		// A binary16 subnormal is an integer multiple of 2^-24.
		units := halfRoundEven(significand, uint(28-exponent))
		value := float64(units) * 0x1p-24
		return math.Float64frombits(sign | math.Float64bits(value))
	}
	rounded := halfRoundEven(significand, 42)
	if rounded == 1<<11 {
		rounded = 1 << 10
		exponent++
		if exponent > 15 {
			return math.Float64frombits(sign | infBits)
		}
	}
	return math.Float64frombits(sign | uint64(exponent+1023)<<52 | (rounded-(1<<10))<<42)
}

func halfRoundEven(bits uint64, shift uint) uint64 {
	out := bits >> shift
	half := uint64(1) << (shift - 1)
	remainder := bits & ((half << 1) - 1)
	if remainder > half || (remainder == half && out&1 != 0) {
		out++
	}
	return out
}
