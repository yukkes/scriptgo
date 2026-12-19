package core

import (
	"math"
	"math/bits"
)

func Absolute(n float64) float64 { return math.Abs(n) }
func Floor(n float64) float64    { return math.Floor(n) }
func Ceiling(n float64) float64  { return math.Ceil(n) }

func Sign(n float64) float64 {
	if n == 0 || math.IsNaN(n) {
		return n
	}
	return math.Copysign(1, n)
}

// Round uses JS's toward-positive-infinity tie rule. Adding 0.5 first
// would double round immediately below a midpoint and lose negative zero.
func Round(n float64) float64 {
	if n == 0 || math.IsInf(n, 0) || math.IsNaN(n) {
		return n
	}
	if n >= -0.5 && n < 0 {
		return math.Copysign(0, n)
	}
	floor := math.Floor(n)
	if n-floor >= 0.5 {
		return floor + 1
	}
	return floor
}

func RoundFloat32(n float64) float64 { return float64(float32(n)) }

func LeadingZeros32(n float64) float64 {
	return float64(bits.LeadingZeros32(uint32FromNumber(n)))
}

func MultiplyInt32(a, b float64) float64 {
	return float64(int32(uint32FromNumber(a) * uint32FromNumber(b)))
}
