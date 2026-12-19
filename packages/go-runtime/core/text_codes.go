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
	appendUTF16Unit(b, uint16(uint32FromNumber(code)))
}

func appendUTF16Unit(b *strings.Builder, u uint16) {
	b.WriteByte(byte(u >> 8))
	b.WriteByte(byte(u))
}

// FromValidCodePoints runs only on bounded numeric packs whose code points
// the compiler proves integral and within the ECMAScript Unicode range.
func FromValidCodePoints(codes ...float64) Text {
	var b strings.Builder
	b.Grow(4 * len(codes))
	for _, code := range codes {
		u := uint32(code)
		if u <= 0xffff {
			appendUTF16Unit(&b, uint16(u))
			continue
		}
		offset := u - 0x10000
		appendUTF16Unit(&b, uint16(0xd800+(offset>>10)))
		appendUTF16Unit(&b, uint16(0xdc00+(offset&0x3ff)))
	}
	return Text(b.String())
}
