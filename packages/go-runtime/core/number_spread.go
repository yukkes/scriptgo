package core

import "math"

// MaximumDenseNumbers folds a statically bounded dense numeric spread with
// JavaScript NaN and signed-zero behavior. The typed emitter proves density.
func MaximumDenseNumbers(values *Array[float64]) float64 {
	out := math.Inf(-1)
	values.eachDense(func(value float64) { out = Maximum(out, value) })
	return out
}

// MinimumDenseNumbers is the corresponding +Infinity-seeded reduction.
func MinimumDenseNumbers(values *Array[float64]) float64 {
	out := math.Inf(1)
	values.eachDense(func(value float64) { out = Minimum(out, value) })
	return out
}
