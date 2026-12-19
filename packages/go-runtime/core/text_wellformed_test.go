package core

import (
	"math"
	"testing"
)

func TestWellFormedAndReverseSearchUseCodeUnitBoundaries(t *testing.T) {
	const value Text = "\xd8\x00\xd8\x00\xdc\x00\xdc\x00"
	const repaired Text = "\xff\xfd\xd8\x00\xdc\x00\xff\xfd"
	if value.IsWellFormed() || !repaired.IsWellFormed() ||
		value.ToWellFormed() != repaired || repaired.ToWellFormed() != repaired {
		t.Fatal("surrogate repair did not preserve the interior pair")
	}
	const oddMatch Text = "\x01\x00\x61\x00"
	const needle Text = "\x00a"
	if oddMatch.LastIndexOf(needle, math.Inf(1)) != -1 ||
		(needle+oddMatch).LastIndexOf(needle, math.NaN()) != 0 ||
		(needle+oddMatch).LastIndexOf("", math.NaN()) != 3 {
		t.Fatal("reverse search used a byte match or defaulted NaN to the start")
	}
}
