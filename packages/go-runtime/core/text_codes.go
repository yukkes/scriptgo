package core

import "strings"

// FromCharCodes converts already evaluated primitive numbers to UTF-16 code
// units. Isolated surrogates remain units rather than being encoded as UTF-8.
func FromCharCodes(codes ...float64) Text {
	var b strings.Builder
	b.Grow(2 * len(codes))
	for _, code := range codes {
		appendCharCode(&b, code)
	}
	return Text(b.String())
}

// FromDenseCharCodes observes a closed numeric array proven by the emitter
// to be short, dense and read-only during this conversion.
func FromDenseCharCodes(codes *Array[float64]) Text {
	var b strings.Builder
	b.Grow(2 * int(codes.Length()))
	codes.eachDense(func(code float64) { appendCharCode(&b, code) })
	return Text(b.String())
}

func appendCharCode(b *strings.Builder, code float64) {
	u := uint16(uint32FromNumber(code))
	b.WriteByte(byte(u >> 8))
	b.WriteByte(byte(u))
}
