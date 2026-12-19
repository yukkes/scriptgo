// Package core contains the small runtime primitives used by generated Go code.
package core

import (
	"io"
	"math"
	"strconv"
	"strings"
)

// ConsoleNumber writes the single-number console.log form. FormatNumber and this
// operation differ for negative zero: Node's inspection preserves the sign.
func ConsoleNumber(out io.Writer, n float64) error {
	if n == 0 && math.Signbit(n) {
		_, err := io.WriteString(out, "-0\n")
		return err
	}
	_, err := io.WriteString(out, FormatNumber(n)+"\n")
	return err
}

// FormatNumber spells a binary64 number using ECMAScript's decimal/exponent
// bounds. In particular, it differs from the Go default at 1e-6 and 1e20.
func FormatNumber(n float64) string {
	switch {
	case math.IsNaN(n):
		return "NaN"
	case math.IsInf(n, 1):
		return "Infinity"
	case math.IsInf(n, -1):
		return "-Infinity"
	case n == 0:
		return "0"
	}
	if a := math.Abs(n); 1e-6 <= a && a < 1e21 {
		return strconv.FormatFloat(n, 'f', -1, 64)
	}
	s := strconv.FormatFloat(n, 'e', -1, 64)
	i := strings.IndexByte(s, 'e')
	return s[:i+2] + strings.TrimLeft(s[i+2:], "0")
}
