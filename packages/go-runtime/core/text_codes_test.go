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

func TestFromDenseCharCodesMatchesPrimitivePack(t *testing.T) {
	a := NewArray[float64]()
	values := []float64{65, 65536 + 66, 0xd83d, 0xde00, -1.9, math.Inf(1)}
	for i, n := range values {
		a.Set(float64(i), n)
	}
	if out := FromDenseCharCodes(a); out != FromCharCodes(values...) {
		t.Fatalf("dense code units %x", string(out))
	}
}

func TestFromValidCodePointsPreservesJSUTF16(t *testing.T) {
	out := FromValidCodePoints(-0.0, 0x41, 0xffff, 0x10000, 0x10ffff, 0xd800, 0xdc00)
	want := Text("\x00\x00\x00A\xff\xff\xd8\x00\xdc\x00\xdb\xff\xdf\xff\xd8\x00\xdc\x00")
	if out != want {
		t.Fatalf("code point units %x, want %x", string(out), string(want))
	}
}
