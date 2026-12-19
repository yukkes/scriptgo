package core

import (
	"math"
	"strings"
)

const jsonNull Text = "\x00n\x00u\x00l\x00l"

func JSONNumber(n float64) Text {
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return jsonNull
	}
	return NumberText(n)
}

// JSONQuote wraps bounded text in JSON quotes, escaping only controls,
// delimiters, and unpaired UTF-16 surrogates. It does not HTML-escape or
// reinterpret an unpaired code unit as a replacement character.
func JSONQuote(s Text) Text {
	var out strings.Builder
	out.Grow(len(s) + 4)
	writeASCII := func(ch byte) {
		out.WriteByte(0)
		out.WriteByte(ch)
	}
	writeASCII('"')
	for i := 0; i < len(s); i += 2 {
		u := s.unit(i)
		if u >= 0xd800 && u <= 0xdbff && i+2 < len(s) {
			next := s.unit(i + 2)
			if next >= 0xdc00 && next <= 0xdfff {
				out.WriteString(string(s[i : i+4]))
				i += 2
				continue
			}
		}
		escape := byte(0)
		switch u {
		case '"', '\\':
			escape = byte(u)
		case '\b':
			escape = 'b'
		case '\t':
			escape = 't'
		case '\n':
			escape = 'n'
		case '\f':
			escape = 'f'
		case '\r':
			escape = 'r'
		}
		switch {
		case escape != 0:
			writeASCII('\\')
			writeASCII(escape)
		case u < 32 || (u >= 0xd800 && u <= 0xdfff):
			const digits = "0123456789abcdef"
			writeASCII('\\')
			writeASCII('u')
			for shift := 12; shift >= 0; shift -= 4 {
				writeASCII(digits[(u>>shift)&15])
			}
		default:
			out.WriteString(string(s[i : i+2]))
		}
	}
	writeASCII('"')
	return Text(out.String())
}
