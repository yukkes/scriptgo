package core

import (
	"errors"
	"math"
	"strings"
	"testing"
)

func TestFormatNumber(t *testing.T) {
	for _, c := range []struct {
		n    float64
		want string
	}{
		{55, "55"},
		{math.Copysign(0, -1), "0"},
		{math.NaN(), "NaN"},
		{math.Inf(1), "Infinity"},
		{math.Inf(-1), "-Infinity"},
		{1e-6, "0.000001"},
		{1e-7, "1e-7"},
		{1e20, "100000000000000000000"},
		{1e21, "1e+21"},
		{math.SmallestNonzeroFloat64, "5e-324"},
	} {
		if got := FormatNumber(c.n); got != c.want {
			t.Errorf("FormatNumber(%v) = %q, want %q", c.n, got, c.want)
		}
	}
}

type refuseWrite struct{}

func (refuseWrite) Write([]byte) (int, error) { return 0, errors.New("write failed") }

func TestConsoleNumber(t *testing.T) {
	var out strings.Builder
	if err := ConsoleNumber(&out, math.Copysign(0, -1)); err != nil || out.String() != "-0\n" {
		t.Fatalf("got %q, %v", out.String(), err)
	}
	if err := ConsoleNumber(refuseWrite{}, 55); err == nil {
		t.Fatal("write error lost")
	}
}
