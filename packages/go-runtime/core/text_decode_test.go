package core

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestUTF8DecoderConsumesMaximalInvalidSubparts(t *testing.T) {
	for _, test := range []struct{ input, want string }{
		{"abc\x00", "abc\x00"},
		{"\xef\xbb\xbf😀", "\ufeff😀"},
		{"\xe2\x82!", "�!"},
		{"\xf0\x9f\xa6", "�"},
		{"\xc0\xaf\x80", "���"},
		{"\xed\xa0\x80", "���"},
		{"\xf4\x90\x80\x80", "����"},
		{"\xef\xbf\xbd", "�"},
	} {
		if s := TextFromUTF8([]byte(test.input)).UTF8(); s != test.want {
			t.Errorf("decode %x = %q, want %q", []byte(test.input), s, test.want)
		}
	}
}

// The golden stream is the UTF-16BE output of Node 24.22.1 Buffer.toString
// for all one-byte inputs, then every ordered pair, with a one-byte output
// length before each result. Raw code units are compared, not UTF-8 display.
func TestUTF8DecoderMatchesExhaustiveShortNodeOracle(t *testing.T) {
	sum := sha256.New()
	add := func(input []byte) {
		decoded := TextFromUTF8(input)
		sum.Write([]byte{byte(len(decoded))})
		sum.Write([]byte(decoded))
	}
	for x := 0; x < 256; x++ {
		add([]byte{byte(x)})
	}
	for x := 0; x < 256; x++ {
		for y := 0; y < 256; y++ {
			add([]byte{byte(x), byte(y)})
		}
	}
	if got := hex.EncodeToString(sum.Sum(nil)); got != "23bc88e2e38989081971e5afec2f2fb85c8a2d62890b19cfede6e4f06b80b8bf" {
		t.Fatalf("short UTF-8 decoder stream differs from Node: %s", got)
	}
}
