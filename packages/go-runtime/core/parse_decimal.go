package core

import (
	"math"
	"strconv"
)

// ParseFloatPrefix implements the string argument lane of ECMAScript
// parseFloat. Parse only the longest valid decimal prefix; neither Go's
// hexadecimal/underscore syntax nor its alternative infinity spellings
// are admitted. ParseFloat supplies the correctly rounded binary64 value.
func ParseFloatPrefix(text Text) float64 {
	s := text.TrimStart()
	i := 0
	negative := false
	if len(s) >= 2 && (s.unit(0) == '+' || s.unit(0) == '-') {
		negative = s.unit(0) == '-'
		i = 2
	}
	const infinity Text = "\x00I\x00n\x00f\x00i\x00n\x00i\x00t\x00y"
	if len(s)-i >= len(infinity) && s[i:i+len(infinity)] == infinity {
		if negative {
			return math.Inf(-1)
		}
		return math.Inf(1)
	}
	digits := func(at int) int {
		for at < len(s) {
			c := s.unit(at)
			if c < '0' || c > '9' {
				break
			}
			at += 2
		}
		return at
	}
	start := i
	i = digits(i)
	haveDigits := i != start
	if i < len(s) && s.unit(i) == '.' {
		i += 2
		end := digits(i)
		haveDigits = haveDigits || end != i
		i = end
	}
	if !haveDigits {
		return math.NaN()
	}
	if i < len(s) && (s.unit(i) == 'e' || s.unit(i) == 'E') {
		first := i + 2
		if first < len(s) && (s.unit(first) == '+' || s.unit(first) == '-') {
			first += 2
		}
		if end := digits(first); end > first {
			i = end
		}
	}
	// Accepted units are all ASCII. Do not decode a potentially much
	// larger or ill-formed suffix. Most prefixes fit on the stack.
	var local [64]byte
	var ascii []byte
	if i/2 <= len(local) {
		ascii = local[:i/2]
	} else {
		ascii = make([]byte, i/2)
	}
	for j := range ascii {
		ascii[j] = s[j*2+1]
	}
	// Range overflow returns the correct signed infinity even with
	// ErrRange. The prefix grammar above rules out ErrSyntax.
	n, _ := strconv.ParseFloat(string(ascii), 64)
	return n
}
