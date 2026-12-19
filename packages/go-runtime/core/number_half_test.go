package core

import (
	"math"
	"testing"
)

func TestRoundFloat16DirectTiesAndBounds(t *testing.T) {
	mid := 1 + 0x1p-11
	zeroBelow := math.Nextafter(0x1p-25, 0)
	zeroAbove := math.Nextafter(0x1p-25, math.Inf(1))
	for _, row := range []struct{ in, want float64 }{
		{mid, 1},
		{math.Nextafter(mid, 2), 1 + 0x1p-10},
		{math.Nextafter(mid, 0), 1},
		{1 + 3*0x1p-11, 1 + 0x1p-9},
		{zeroBelow, 0},
		{zeroAbove, 0x1p-24},
		{-0x1p-25, math.Copysign(0, -1)},
		{0x1p-14 - 0x1p-25, 0x1p-14},
		{65519.99999, 65504},
		{65520, math.Inf(1)},
		{-65520, math.Inf(-1)},
	} {
		if got := RoundFloat16(row.in); math.Float64bits(got) != math.Float64bits(row.want) {
			t.Errorf("RoundFloat16(%g) = %g (%x), want %g (%x)", row.in, got,
				math.Float64bits(got), row.want, math.Float64bits(row.want))
		}
	}
}
