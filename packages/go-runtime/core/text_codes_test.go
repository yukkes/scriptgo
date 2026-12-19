package core

import (
	"math"
	"testing"
)

func TestFromCharCodesUTF16Units(t *testing.T) {
	v := FromCharCodes(-0.1, -1.9, math.Inf(1), math.NaN(), 65536+65, 0xd83d, 0xde00, 0xd800)
	want := Text("\x00\x00\xff\xff\x00\x00\x00\x00\x00A\xd8\x3d\xde\x00\xd8\x00")
	if v != want {
		t.Fatalf("UTF-16 units %x, want %x", string(v), string(want))
	}
	if FromCharCodes() != "" {
		t.Fatal("no arguments must produce empty text")
	}
}
