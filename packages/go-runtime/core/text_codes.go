package core

import "strings"

// FromCharCodes converts already evaluated primitive numbers to UTF-16 code
// units. Isolated surrogates remain units rather than being encoded as UTF-8.
func FromCharCodes(codes ...float64) Text {
	var b strings.Builder
	b.Grow(2 * len(codes))
	for _, code := range codes {
		u := uint16(uint32FromNumber(code))
		b.WriteByte(byte(u >> 8))
		b.WriteByte(byte(u))
	}
	return Text(b.String())
}
