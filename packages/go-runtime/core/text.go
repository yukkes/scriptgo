package core

import (
	"io"
	"math"
	"strings"
	"unicode/utf16"
)

// Text is immutable, big-endian UTF-16 stored in a Go string. Byte equality
// and ordering therefore agree with JavaScript code-unit equality and
// ordering, including isolated surrogates. Convert only at a host boundary.
type Text string

func (s Text) Length() float64 { return float64(len(s) / 2) }

func (s Text) index(index float64) (int, bool) {
	if math.IsNaN(index) {
		index = 0
	}
	x := math.Trunc(index)
	if x < 0 || x >= s.Length() {
		return 0, false
	}
	return int(x) * 2, true
}
func (s Text) unit(i int) uint16 { return uint16(s[i])<<8 | uint16(s[i+1]) }

func (s Text) CharAt(index float64) Text {
	if i, ok := s.index(index); ok {
		return s[i : i+2]
	}
	return ""
}
func (s Text) CharCodeAt(index float64) float64 {
	if i, ok := s.index(index); ok {
		return float64(s.unit(i))
	}
	return math.NaN()
}

// codePoint joins only complete surrogate pairs. A lone code unit is
// returned unchanged rather than projected to U+FFFD.
func (s Text) codePoint(at int) (uint32, int) {
	c := uint32(s.unit(at))
	at += 2
	if c >= 0xd800 && c <= 0xdbff && at < len(s) {
		d := uint32(s.unit(at))
		if d >= 0xdc00 && d <= 0xdfff {
			return 0x10000 + ((c - 0xd800) << 10) + (d - 0xdc00), at + 2
		}
	}
	return c, at
}

// UTF8 is the Node-like text output projection. It joins surrogate pairs
// and uses U+FFFD for isolated UTF-16 units, without changing the Text.
func (s Text) UTF8() string {
	var b strings.Builder
	b.Grow(len(s) / 2)
	for i := 0; i < len(s); i += 2 {
		r := rune(s.unit(i))
		if utf16.IsSurrogate(r) {
			if 0xD800 <= r && r <= 0xDBFF && i+3 < len(s) {
				low := rune(s.unit(i + 2))
				if 0xDC00 <= low && low <= 0xDFFF {
					b.WriteRune(utf16.DecodeRune(r, low))
					i += 2
					continue
				}
			}
			r = '\uFFFD'
		}
		b.WriteRune(r)
	}
	return b.String()
}

func ConsoleText(out io.Writer, s Text) error {
	_, err := io.WriteString(out, s.UTF8()+"\n")
	return err
}

func asciiText(ascii string) Text {
	var b strings.Builder
	b.Grow(len(ascii) * 2)
	for i := 0; i < len(ascii); i++ {
		b.WriteByte(0)
		b.WriteByte(ascii[i])
	}
	return Text(b.String())
}

func NumberText(n float64) Text { return asciiText(FormatNumber(n)) }
func BooleanText(b bool) Text {
	if b {
		return "\x00t\x00r\x00u\x00e"
	}
	return "\x00f\x00a\x00l\x00s\x00e"
}
