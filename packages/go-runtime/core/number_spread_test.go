package core

import (
	"math"
	"testing"
)

func TestDenseNumericSpreadMinMax(t *testing.T) {
	empty := ArrayFromDense([]float64{})
	if !math.IsInf(MinimumDenseNumbers(empty), 1) || !math.IsInf(MaximumDenseNumbers(empty), -1) {
		t.Fatal("empty numeric spread must return the seeded infinities")
	}
	zero := ArrayFromDense([]float64{0, math.Copysign(0, -1), 0})
	if !math.Signbit(MinimumDenseNumbers(zero)) || math.Signbit(MaximumDenseNumbers(zero)) {
		t.Fatal("numeric spread lost signed zero")
	}
	poison := ArrayFromDense([]float64{math.Inf(1), math.NaN(), math.Inf(-1)})
	if !math.IsNaN(MinimumDenseNumbers(poison)) || !math.IsNaN(MaximumDenseNumbers(poison)) {
		t.Fatal("numeric spread did not preserve NaN poisoning")
	}
}
