package rt

import (
	"strings"
	"unicode/utf8"
)

// Lone UTF-16 surrogates. JavaScript strings are UTF-16 and may hold a
// surrogate without its pair ("🎉"[0], String.fromCharCode(0xD83C)). Go
// strings here are UTF-8, so such a unit is kept as its WTF-8 form: the
// three bytes ED A0..BF xx that UTF-8 leaves unused. Concatenation (StrCat)
// joins a high and a low surrogate that meet into the 4-byte UTF-8 of their
// code point, as JS does by putting the units side by side. Text leaving the
// program as UTF-8 (UTF8) has lone surrogates replaced by U+FFFD, as Node's
// encoder does.

// surrogateAt reports whether s holds a WTF-8 surrogate at i.
func surrogateAt(s string, i int) bool {
	return i+2 < len(s) && s[i] == 0xED && s[i+1] >= 0xA0 && s[i+2]&0xC0 == 0x80
}

// hasSurrogate reports whether s holds any WTF-8 surrogate.
func hasSurrogate(s string) bool {
	for i := 0; ; {
		j := strings.IndexByte(s[i:], 0xED)
		if j < 0 {
			return false
		}
		i += j
		if surrogateAt(s, i) {
			return true
		}
		i++
	}
}

// decodeWTF8 is utf8.DecodeRuneInString that also reads a WTF-8 surrogate
// (its rune is the surrogate's code unit).
func decodeWTF8(s string) (rune, int) {
	if surrogateAt(s, 0) {
		return rune(0xD000 | rune(s[1]&0x3F)<<6 | rune(s[2]&0x3F)), 3
	}
	return utf8.DecodeRuneInString(s)
}

// appendWTF8 appends r, or the WTF-8 form of a surrogate code unit.
func appendWTF8(b []byte, r rune) []byte {
	if r >= 0xD800 && r <= 0xDFFF {
		return append(b, 0xED, byte(0x80|(r>>6)&0x3F), byte(0x80|r&0x3F))
	}
	return utf8.AppendRune(b, r)
}

// unitsOf is s in UTF-16 code units.
func unitsOf(s string) []uint16 {
	u := make([]uint16, 0, len(s))
	for i := 0; i < len(s); {
		r, n := decodeWTF8(s[i:])
		i += n
		if r >= 0x10000 {
			r -= 0x10000
			u = append(u, uint16(0xD800+(r>>10)), uint16(0xDC00+(r&0x3FF)))
		} else {
			u = append(u, uint16(r))
		}
	}
	return u
}

// unitLen is the number of UTF-16 code units of the character at the start
// of s, and its byte length.
func unitLen(s string) (units, size int) {
	r, n := decodeWTF8(s)
	if r >= 0x10000 {
		return 2, n
	}
	return 1, n
}

// fromUnits is the string of UTF-16 code units u: pairs become their code
// point, lone surrogates their WTF-8 form.
func fromUnits(u []uint16) string {
	b := make([]byte, 0, len(u))
	for i := 0; i < len(u); i++ {
		c := rune(u[i])
		if c >= 0xD800 && c <= 0xDBFF && i+1 < len(u) && u[i+1] >= 0xDC00 && u[i+1] <= 0xDFFF {
			b = utf8.AppendRune(b, 0x10000+(c-0xD800)<<10+(rune(u[i+1])-0xDC00))
			i++
			continue
		}
		b = appendWTF8(b, c)
	}
	return string(b)
}

// StrCat is a + b on strings: a high surrogate ending a and a low one
// starting b become one character. It is not inlined: each call site stays
// as small as the runtime.concatstring2 call it replaces.
//
//go:noinline
func StrCat(a, b string) string {
	if n := len(a); n >= 3 && len(b) >= 3 && a[n-3] == 0xED && b[0] == 0xED && a[n-2]&0xF0 == 0xA0 && b[1]&0xF0 == 0xB0 {
		return joinSurrogates(a, b)
	}
	return strAppend(a, b)
}

func joinSurrogates(a, b string) string {
	hi, _ := decodeWTF8(a[len(a)-3:])
	lo, _ := decodeWTF8(b)
	r := 0x10000 + (hi-0xD800)<<10 + (lo - 0xDC00)
	var buf [4]byte
	return a[:len(a)-3] + string(utf8.AppendRune(buf[:0], r)) + b[3:]
}

// strJoin is strings.Join for JS strings (Array.prototype.join).
func strJoin(parts []string, sep string) string {
	s := strings.Join(parts, sep)
	if !hasSurrogate(s) {
		return s
	}
	return fromUnits(unitsOf(s))
}

// UTF8 is s as UTF-8 for output: lone surrogates become U+FFFD.
func UTF8(s string) string {
	if !hasSurrogate(s) {
		return s
	}
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); {
		if surrogateAt(s, i) {
			b = append(b, "\uFFFD"...)
			i += 3
			continue
		}
		b = append(b, s[i])
		i++
	}
	return string(b)
}

// StrIsWellFormed is String.prototype.isWellFormed.
func StrIsWellFormed(s string) bool { return !hasSurrogate(s) }

// StrToWellFormed is String.prototype.toWellFormed.
func StrToWellFormed(s string) string { return UTF8(s) }

// DecodeUTF8 decodes bytes as UTF-8 the way TextDecoder and Buffer do:
// each maximal invalid subpart becomes U+FFFD (WHATWG "UTF-8 decode"), and
// encoded surrogates (ED A0..BF ..) are invalid too.
func DecodeUTF8(data []byte) string {
	if isStrictUTF8(data) {
		return string(data)
	}
	var b strings.Builder
	b.Grow(len(data) + 8)
	for i := 0; i < len(data); {
		c := data[i]
		if c < 0x80 {
			b.WriteByte(c)
			i++
			continue
		}
		need, lo, hi := 0, byte(0x80), byte(0xBF)
		switch {
		case c >= 0xC2 && c <= 0xDF:
			need = 1
		case c == 0xE0:
			need, lo = 2, 0xA0
		case c >= 0xE1 && c <= 0xEC, c == 0xEE, c == 0xEF:
			need = 2
		case c == 0xED:
			need, hi = 2, 0x9F
		case c == 0xF0:
			need, lo = 3, 0x90
		case c >= 0xF1 && c <= 0xF3:
			need = 3
		case c == 0xF4:
			need, hi = 3, 0x8F
		default:
			b.WriteString("\uFFFD")
			i++
			continue
		}
		j := i + 1
		ok := true
		for k := 0; k < need; k++ {
			if j >= len(data) || data[j] < lo || data[j] > hi {
				ok = false
				break
			}
			lo, hi = 0x80, 0xBF
			j++
		}
		if !ok {
			b.WriteString("\uFFFD")
			i = j
			continue
		}
		b.Write(data[i:j])
		i = j
	}
	return b.String()
}

// isStrictUTF8 is utf8.Valid without encoded surrogates.
func isStrictUTF8(data []byte) bool {
	for i := 0; i < len(data); i++ {
		c := data[i]
		if c < 0x80 {
			continue
		}
		if !utf8.Valid(data[i:]) {
			return false
		}
		// Valid from here on; only surrogates (ED A0..BF) remain to check.
		for ; i+1 < len(data); i++ {
			if data[i] == 0xED && data[i+1] >= 0xA0 {
				return false
			}
		}
		return true
	}
	return true
}
