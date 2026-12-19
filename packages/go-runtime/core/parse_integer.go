package core

import (
	"math"
	"math/bits"
	"runtime"
	"strconv"
)

// ParseIntPrefix is the typed string/number lane of ECMAScript parseInt.
// Digit scanning happens in UTF-16 so an unpaired surrogate stops the
// digit prefix, just like any other unit outside the ASCII digit alphabet.
func ParseIntPrefix(text Text, radix float64) float64 {
	s := text.TrimStart()
	i := 0
	negative := false
	if len(s) >= 2 && (s.unit(0) == '+' || s.unit(0) == '-') {
		negative = s.unit(0) == '-'
		i = 2
	}
	base := int32(uint32FromNumber(radix))
	if base != 0 && (base < 2 || base > 36) {
		return math.NaN()
	}
	if (base == 0 || base == 16) && len(s)-i >= 4 &&
		s.unit(i) == '0' && (s.unit(i+2) == 'x' || s.unit(i+2) == 'X') {
		base = 16
		i += 4
	}
	if base == 0 {
		base = 10
	}
	start := i
	for i < len(s) && s.unit(i) == '0' {
		i += 2
	}
	if i == len(s) || parseASCIIDigit(s.unit(i)) >= base {
		if i == start {
			return math.NaN()
		}
		if negative {
			return math.Copysign(0, -1)
		}
		return 0
	}
	start = i
	for i < len(s) && parseASCIIDigit(s.unit(i)) < base {
		i += 2
	}
	digits := s[start:i]
	var n float64
	switch {
	case base == 10:
		n = decimalInteger(digits)
	case base&(base-1) == 0:
		n = powerRadixInteger(digits, uint(bits.TrailingZeros32(uint32(base))))
	default:
		n = approximateRadixInteger(digits, uint32(base))
	}
	if negative {
		return -n
	}
	return n
}

func parseASCIIDigit(unit uint16) int32 {
	switch {
	case unit >= '0' && unit <= '9':
		return int32(unit - '0')
	case unit >= 'a' && unit <= 'z':
		return int32(unit-'a') + 10
	case unit >= 'A' && unit <= 'Z':
		return int32(unit-'A') + 10
	default:
		return 36
	}
}

func decimalInteger(digits Text) float64 {
	count := len(digits) / 2
	if count <= 15 {
		var exact uint64
		for i := 1; i < len(digits); i += 2 {
			exact = exact*10 + uint64(digits[i]-'0')
		}
		return float64(exact)
	}
	if count > 309 {
		return math.Inf(1)
	}
	var ascii [309]byte
	for i := 0; i < count; i++ {
		ascii[i] = digits[i*2+1]
	}
	// Only ASCII digits entered this branch; overflow is signed by the
	// caller. The standard conversion rounds long decimal strings once.
	n, _ := strconv.ParseFloat(string(ascii[:count]), 64)
	return n
}

// Only the top 53 bits, the guard bit and a sticky bit are needed to
// round a power-of-two radix. No per-digit bignum or heap allocation.
func powerRadixInteger(digits Text, width uint) float64 {
	first := uint64(parseASCIIDigit(digits.unit(0)))
	rest := len(digits)/2 - 1
	if rest > 1024/int(width) {
		return math.Inf(1)
	}
	top := first
	length := uint(bits.Len64(first))
	total := length + uint(rest)*width
	if total > 1024 {
		return math.Inf(1)
	}
	sticky := false
	for i := 2; i < len(digits); i += 2 {
		next := uint64(parseASCIIDigit(digits.unit(i)))
		take := min(width, 54-length)
		dropped := width - take
		top = top<<take | next>>dropped
		sticky = sticky || next&((1<<dropped)-1) != 0
		length += take
	}
	if total < 54 {
		return float64(top)
	}
	guard := top&1 != 0
	mantissa := top >> 1
	if guard && (sticky || mantissa&1 != 0) {
		mantissa++
	}
	return math.Ldexp(float64(mantissa), int(total)-53)
}

// For the other radixes ECMAScript permits approximation. Follow the
// same 32-bit chunk sizes as V8 and the pinned upstream ScriptC C runtime.
// GNU Linux Node x64 lands on two roundings, arm64 on one; keep the
// matching operation explicit (Go may otherwise fuse the former).
func approximateRadixInteger(digits Text, base uint32) float64 {
	const maxMultiplier = uint32(0xffffffff) / 36
	var out float64
	var i int
	for i < len(digits) {
		part, multiplier := uint32(0), uint32(1)
		for i < len(digits) && multiplier*base <= maxMultiplier {
			part = part*base + uint32(parseASCIIDigit(digits.unit(i)))
			multiplier *= base
			i += 2
		}
		if runtime.GOARCH == "arm64" {
			out = math.FMA(out, float64(multiplier), float64(part))
		} else {
			out = float64(out*float64(multiplier)) + float64(part)
		}
		// All remaining contributions are positive or zero.
		if math.IsInf(out, 1) {
			return out
		}
	}
	return out
}
