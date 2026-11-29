package rt

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Strings are Go strings holding UTF-8. JavaScript measures and indexes them
// in UTF-16 code units, so these helpers convert positions; ASCII strings
// take the fast path.

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// StrLen is the length property of a string.
func StrLen(s string) float64 {
	if isASCII(s) {
		return float64(len(s))
	}
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return float64(n)
}

func units(s string) []uint16 { return utf16.Encode([]rune(s)) }

func fromUnits(u []uint16) string { return string(utf16.Decode(u)) }

// StrSlice is String.prototype.slice.
func StrSlice(s string, args ...float64) string {
	if isASCII(s) {
		start, end := sliceBounds(len(s), args)
		return s[start:end]
	}
	u := units(s)
	start, end := sliceBounds(len(u), args)
	return fromUnits(u[start:end])
}

// StrSubstring is String.prototype.substring.
func StrSubstring(s string, start float64, end ...float64) string {
	n := StrLen(s)
	clamp := func(x float64) float64 {
		if x != x || x < 0 {
			return 0
		}
		if x > n {
			return n
		}
		return x
	}
	a, b := clamp(start), n
	if len(end) > 0 {
		b = clamp(end[0])
	}
	if a > b {
		a, b = b, a
	}
	return StrSlice(s, a, b)
}

// StrCharAt is String.prototype.charAt.
func StrCharAt(s string, i float64) string {
	if i < 0 || i >= StrLen(s) {
		return ""
	}
	return StrSlice(s, i, i+1)
}

// StrIndexOf is String.prototype.indexOf.
func StrIndexOf(s, sub string) float64 {
	i := strings.Index(s, sub)
	if i < 0 {
		return -1
	}
	return StrLen(s[:i])
}

// StrCharCodeAt is String.prototype.charCodeAt.
func StrCharCodeAt(s string, i float64) float64 {
	u := units(s)
	n := int(i)
	if n < 0 || n >= len(u) {
		return nan()
	}
	return float64(u[n])
}

// StrRepeat is String.prototype.repeat.
func StrRepeat(s string, n float64) string { return strings.Repeat(s, int(n)) }

// StrPadStart is String.prototype.padStart.
func StrPadStart(s string, n float64, pad ...string) string {
	return pad2(s, n, pad, true)
}

// StrPadEnd is String.prototype.padEnd.
func StrPadEnd(s string, n float64, pad ...string) string {
	return pad2(s, n, pad, false)
}

func pad2(s string, n float64, pad []string, start bool) string {
	p := " "
	if len(pad) > 0 {
		p = pad[0]
	}
	missing := int(n - StrLen(s))
	if missing <= 0 || p == "" {
		return s
	}
	fill := StrSlice(strings.Repeat(p, missing/int(StrLen(p))+1), 0, float64(missing))
	if start {
		return fill + s
	}
	return s + fill
}

// StrSplit is String.prototype.split with a string separator.
func StrSplit(s, sep string) *Array[string] {
	if sep == "" {
		u := units(s)
		out := make([]string, len(u))
		for i := range u {
			out[i] = fromUnits(u[i : i+1])
		}
		return NewArray(out...)
	}
	return NewArray(strings.Split(s, sep)...)
}

// StrTrim is String.prototype.trim.
func StrTrim(s string) string { return strings.TrimSpace(s) }

func nan() float64 { return ToNumber(Undefined) }
