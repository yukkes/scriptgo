package core

import (
	"io"
	"math"
	"strconv"
	"strings"
)

func primitiveString(v Val) Text {
	if v.Tag == NumberTag {
		return NumberText(v.Num)
	}
	return InspectScalar(v)
}

func primitiveNumeric(v Val) float64 {
	switch v.Tag {
	case NumberTag, BooleanTag:
		return v.Num
	case NullTag:
		return 0
	case TextTag:
		return textNumeric(v.NarrowText())
	default:
		return math.NaN()
	}
}

func textNumeric(s Text) float64 {
	s = s.Trim()
	if s == "" {
		return 0
	}
	if s == asciiText("Infinity") || s == asciiText("+Infinity") {
		return math.Inf(1)
	}
	if s == asciiText("-Infinity") {
		return math.Inf(-1)
	}
	if len(s) >= 4 && s.unit(0) == '0' {
		var bits uint
		switch s.unit(2) {
		case 'x', 'X':
			bits = 4
		case 'o', 'O':
			bits = 3
		case 'b', 'B':
			bits = 1
		}
		if bits != 0 {
			i := 4
			for i < len(s) && s.unit(i) == '0' {
				i += 2
			}
			if i == len(s) {
				if len(s) == 4 {
					return math.NaN()
				}
				return 0
			}
			digits := s[i:]
			for j := 0; j < len(digits); j += 2 {
				if parseASCIIDigit(digits.unit(j)) >= 1<<bits {
					return math.NaN()
				}
			}
			return powerRadixInteger(digits, bits)
		}
	}
	var small [64]byte
	var ascii []byte
	if len(s)/2 <= len(small) {
		ascii = small[:len(s)/2]
	} else {
		ascii = make([]byte, len(s)/2)
	}
	for i := range ascii {
		c := s.unit(2 * i)
		if (c < '0' || c > '9') && c != '-' && c != '+' && c != '.' && c != 'e' && c != 'E' {
			return math.NaN()
		}
		ascii[i] = byte(c)
	}
	n, err := strconv.ParseFloat(string(ascii), 64)
	if err != nil && !math.IsInf(n, 0) {
		return math.NaN()
	}
	return n
}

func quoteInspectText(s Text) Text {
	const upper = "0123456789ABCDEF"
	const lower = "0123456789abcdef"
	var b strings.Builder
	quote := byte(39)
	var apostrophe, double, backtick, interpolation bool
	for i := 0; i < len(s); i += 2 {
		switch s.unit(i) {
		case 39:
			apostrophe = true
		case '"':
			double = true
		case 96:
			backtick = true
		case '$':
			interpolation = interpolation || (i+2 < len(s) && s.unit(i+2) == '{')
		}
	}
	if apostrophe && !double {
		quote = '"'
	} else if apostrophe && double && !backtick && !interpolation {
		quote = 96
	}
	ascii := func(s string) {
		for i := 0; i < len(s); i++ {
			b.WriteByte(0)
			b.WriteByte(s[i])
		}
	}
	b.WriteByte(0)
	b.WriteByte(quote)
	for i := 0; i < len(s); i += 2 {
		u := s.unit(i)
		if u == uint16(quote) || u == '\\' {
			ascii("\\" + string(byte(u)))
		} else if u >= 8 && u <= 13 && u != 11 {
			ascii("\\" + "btnvfr"[u-8:u-7])
		} else if u < 32 || (u >= 127 && u <= 159) {
			ascii("\\x" + upper[u>>4:u>>4+1] + upper[u&15:u&15+1])
		} else if u >= 0xd800 && u <= 0xdfff &&
			!((u <= 0xdbff && i+2 < len(s) && s.unit(i+2) >= 0xdc00 && s.unit(i+2) <= 0xdfff) ||
				(u >= 0xdc00 && i >= 2 && s.unit(i-2) >= 0xd800 && s.unit(i-2) <= 0xdbff)) {
			ascii("\\u" + lower[u>>12:u>>12+1] + lower[(u>>8)&15:(u>>8)&15+1] +
				lower[(u>>4)&15:(u>>4)&15+1] + lower[u&15:u&15+1])
		} else {
			b.WriteString(string(s[i : i+2]))
		}
	}
	b.WriteByte(0)
	b.WriteByte(quote)
	return Text(b.String())
}

func inspectTextDefault(s Text) Text {
	trailer := Text("")
	if len(s) > 20000 {
		left := len(s)/2 - 10000
		s = s[:20000]
		suffix := ""
		if left != 1 {
			suffix = "s"
		}
		trailer = asciiText("... " + strconv.Itoa(left) + " more character" + suffix)
	}
	if len(s) <= 152 {
		return quoteInspectText(s) + trailer
	}
	var b strings.Builder
	start := 0
	for i := 0; i+2 < len(s); i += 2 {
		if s.unit(i) != '\n' {
			continue
		}
		b.WriteString(string(quoteInspectText(s[start : i+2])))
		b.WriteString(string(asciiText(" +\n  ")))
		start = i + 2
	}
	b.WriteString(string(quoteInspectText(s[start:])))
	b.WriteString(string(trailer))
	return Text(b.String())
}

// ConsoleFormat uses Node's default number/primitive display with no user
// inspector, user object, color, or host formatting hook.
func ConsoleFormat(out io.Writer, first Text, args ...Val) error {
	return ConsoleText(out, FormatPrimitiveConsole(first, args...))
}

func FormatPrimitiveConsole(head Text, args ...Val) Text {
	if len(args) == 0 {
		return head
	}
	var b strings.Builder
	next, start := 0, 0
	for i := 0; i+2 < len(head); i += 2 {
		if head.unit(i) != '%' {
			continue
		}
		i += 2
		op := head.unit(i)
		if op == '%' {
			b.WriteString(string(head[start:i]))
			start = i + 2
			continue
		}
		if next >= len(args) {
			continue
		}
		v := args[next]
		var rendered Text
		switch op {
		case 's':
			rendered = InspectScalar(v)
		case 'd':
			rendered = InspectNumberText(primitiveNumeric(v))
		case 'i':
			rendered = InspectNumberText(ParseIntPrefix(primitiveString(v), 0))
		case 'f':
			rendered = InspectNumberText(ParseFloatPrefix(primitiveString(v)))
		case 'j':
			switch v.Tag {
			case TextTag:
				rendered = JSONQuote(v.NarrowText())
			case NumberTag:
				rendered = JSONNumber(v.Num)
			default:
				rendered = InspectScalar(v)
			}
		case 'o', 'O':
			if v.Tag == TextTag {
				rendered = inspectTextDefault(v.NarrowText())
			} else {
				rendered = InspectScalar(v)
			}
		case 'c':
			rendered = ""
		default:
			continue
		}
		next++
		b.WriteString(string(head[start : i-2]))
		b.WriteString(string(rendered))
		start = i + 2
	}
	b.WriteString(string(head[start:]))
	for _, v := range args[next:] {
		b.WriteString("\x00 ")
		b.WriteString(string(InspectScalar(v)))
	}
	return Text(b.String())
}
