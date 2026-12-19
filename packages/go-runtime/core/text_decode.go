package core

import (
	"unicode/utf16"
	"unicode/utf8"
)

// TextFromUTF8 decodes host UTF-8 using a replacement per maximal invalid
// subpart, as Node buffers do. Unlike strings.ToValidUTF8, the decoder does
// not consolidate adjacent invalid leading bytes into one replacement.
func TextFromUTF8(bytes []byte) Text {
	out := make([]byte, 0, len(bytes))
	for len(bytes) != 0 {
		r, width := utf8.DecodeRune(bytes)
		if r == utf8.RuneError && width == 1 {
			width = invalidPrefixLength(bytes)
		}
		bytes = bytes[width:]
		if r <= 0xffff {
			out = appendUnit(out, uint16(r))
		} else {
			high, low := utf16.EncodeRune(r)
			out = appendUnit(appendUnit(out, uint16(high)), uint16(low))
		}
	}
	return Text(out)
}

func appendUnit(out []byte, unit uint16) []byte { return append(out, byte(unit>>8), byte(unit)) }

// For invalid input, consume the leading byte and every valid continuation
// in its prefix. The first offending byte is reconsidered as a new leader.
func invalidPrefixLength(bytes []byte) int {
	lead, count := bytes[0], 0
	minimum, maximum := byte(0x80), byte(0xbf)
	switch {
	case 0xc2 <= lead && lead <= 0xdf:
		count = 1
	case 0xe0 <= lead && lead <= 0xef:
		count = 2
		if lead == 0xe0 {
			minimum = 0xa0
		}
		if lead == 0xed {
			maximum = 0x9f
		}
	case 0xf0 <= lead && lead <= 0xf4:
		count = 3
		if lead == 0xf0 {
			minimum = 0x90
		}
		if lead == 0xf4 {
			maximum = 0x8f
		}
	}
	i := 1
	for ; i <= count && i < len(bytes); i++ {
		if b := bytes[i]; b < minimum || b > maximum {
			break
		}
		minimum, maximum = 0x80, 0xbf
	}
	return i
}
