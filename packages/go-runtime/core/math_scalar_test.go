package core

import (
	"math"
	"testing"
)

func TestRoundUsesExactMidpointAndSignedZero(t *testing.T) {
	if got := Round(math.Nextafter(0.5, 0)); got != 0 || math.Signbit(got) {
		t.Fatalf("round below 0.5 = %v, want +0", got)
	}
	if got := Round(-0.5); got != 0 || !math.Signbit(got) {
		t.Fatalf("round at -0.5 = %v, want -0", got)
	}
	if Round(math.Nextafter(-0.5, -1)) != -1 || Round(0.5) != 1 || Round(-3.5) != -3 {
		t.Fatal("round did not choose the JS midpoint direction")
	}
	if got := RoundFloat32(-math.SmallestNonzeroFloat64); got != 0 || !math.Signbit(got) {
		t.Fatalf("negative f32 underflow = %v, want -0", got)
	}
	if got := MultiplyInt32(0xffffffff, 5); got != -5 {
		t.Fatalf("imul wrapping = %v, want -5", got)
	}
}
