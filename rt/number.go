package rt

import (
	"math"
	"math/big"
	"math/rand/v2"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"unsafe"
)

// Lazy page table for small non-negative integers (0..32767): avoids repeated
// strconv.FormatInt heap allocations when stringifying numeric IDs/indices,
// while allocating zero memory for untouched pages.
const (
	numStrPageShift = 7
	numStrPageSize  = 1 << numStrPageShift // 128
	numStrNumPages  = 256                  // 256 * 128 = 32768 (0..32767)
	numStrMaxCached = numStrNumPages * numStrPageSize
)

var numStrPages [numStrNumPages]atomic.Pointer[[numStrPageSize]string]

//go:noinline
func initNumStrPage(page int) *[numStrPageSize]string {
	var p [numStrPageSize]string
	base := page << numStrPageShift
	var buf [numStrPageSize * 6]byte
	b := buf[:0]
	var offs [numStrPageSize + 1]uint16
	for i := 0; i < numStrPageSize; i++ {
		offs[i] = uint16(len(b))
		b = strconv.AppendInt(b, int64(base+i), 10)
	}
	offs[numStrPageSize] = uint16(len(b))
	s := string(b)
	for i := 0; i < numStrPageSize; i++ {
		p[i] = s[offs[i]:offs[i+1]]
	}
	if numStrPages[page].CompareAndSwap(nil, &p) {
		return &p
	}
	return numStrPages[page].Load()
}

func cachedIntString(n int) string {
	page := n >> numStrPageShift
	p := numStrPages[page].Load()
	if p == nil {
		p = initNumStrPage(page)
	}
	return p[n&(numStrPageSize-1)]
}

// NumberToString is Number::toString with radix 10 (ECMA-262 6.1.6.1.20).
func NumberToString(x float64) string {
	switch {
	case math.IsNaN(x):
		return "NaN"
	case x == 0:
		return "0"
	case math.IsInf(x, 1):
		return "Infinity"
	case math.IsInf(x, -1):
		return "-Infinity"
	case x < 0:
		return "-" + NumberToString(-x)
	case x < 1e15 && x == math.Trunc(x):
		// An integer below 10^15 prints as its digits (no exponent form).
		n := int64(x)
		if uint64(n) < numStrMaxCached {
			return cachedIntString(int(n))
		}
		return strconv.FormatInt(n, 10)
	}
	// Shortest round-trip digits d1..dk and exponent n such that
	// x = 0.d1..dk × 10^n.
	e := strconv.FormatFloat(x, 'e', -1, 64) // d.ddde±XX
	mant, exp, _ := strings.Cut(e, "e")
	digits := strings.Replace(mant, ".", "", 1)
	k := len(digits)
	p, _ := strconv.Atoi(exp)
	n := p + 1
	switch {
	case k <= n && n <= 21:
		return digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		return digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		return "0." + strings.Repeat("0", -n) + digits
	}
	sign := "+"
	if n-1 < 0 {
		sign = "-"
	}
	ex := strconv.Itoa(abs(n - 1))
	if k == 1 {
		return digits + "e" + sign + ex
	}
	return digits[:1] + "." + digits[1:] + "e" + sign + ex
}

func abs(i int) int {
	if i < 0 {
		return -i
	}
	return i
}

// parseNumberLiteral reads a trimmed StringNumericLiteral; anything else is NaN.
func parseNumberLiteral(t string) float64 {
	switch t {
	case "Infinity", "+Infinity":
		return math.Inf(1)
	case "-Infinity":
		return math.Inf(-1)
	}
	if len(t) > 2 && t[0] == '0' {
		base := 0
		switch t[1] {
		case 'x', 'X':
			base = 16
		case 'o', 'O':
			base = 8
		case 'b', 'B':
			base = 2
		}
		if base != 0 {
			u, err := strconv.ParseUint(t[2:], base, 64)
			if err != nil {
				return math.NaN()
			}
			return float64(u)
		}
	}
	for _, c := range t {
		if !(c >= '0' && c <= '9' || c == '.' || c == 'e' || c == 'E' || c == '+' || c == '-') {
			return math.NaN()
		}
	}
	f, err := strconv.ParseFloat(t, 64)
	if err != nil {
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return f
		}
		return math.NaN()
	}
	return f
}

// ToInt32 is the ToInt32 abstract operation, used by the bitwise operators.
// Covers both signed and unsigned 32-bit integers ([-2^31, 2^32-1]) inline
// so high-bit flags (e.g. 1<<31) do not fall through to toInt32Slow.
func ToInt32(x float64) int32 {
	if i := int64(x); uint64(i+0x80000000) <= 0x17fffffff {
		return int32(i) // truncates toward zero, as ToInt32 does
	}
	return toInt32Slow(x)
}

//go:noinline
func toInt32Slow(x float64) int32 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return 0
	}
	return int32(uint32(int64(math.Trunc(math.Mod(x, 4294967296)))))
}

// ToUint32 is the ToUint32 abstract operation.
func ToUint32(x float64) uint32 {
	return uint32(ToInt32(x))
}

// OptToInt32 is ToInt32 on an optional number (undefined -> NaN -> 0).
func OptToInt32(o Opt[float64]) int32 {
	if !o.Ok {
		return 0
	}
	return ToInt32(o.V)
}

// OptToUint32 is ToUint32 on an optional number (undefined -> NaN -> 0).
func OptToUint32(o Opt[float64]) uint32 {
	if !o.Ok {
		return 0
	}
	return uint32(ToInt32(o.V))
}

// Mod is the % operator on numbers.
func Mod(a, b float64) float64 {
	return math.Mod(a, b)
}

// IsInteger reports Number.isInteger.
func IsInteger(x float64) bool {
	return !math.IsInf(x, 0) && !math.IsNaN(x) && math.Trunc(x) == x
}

// IsFinite reports Number.isFinite / global isFinite.
func IsFinite(x float64) bool {
	return !math.IsInf(x, 0) && !math.IsNaN(x)
}

// IsSafeInteger reports Number.isSafeInteger.
func IsSafeInteger(x float64) bool {
	return IsInteger(x) && math.Abs(x) <= 9007199254740991
}

// NumberToFixed is Number.prototype.toFixed.
func NumberToFixed(x float64, digits ...float64) string {
	d := 0
	if len(digits) > 0 {
		d = int(digits[0])
	}
	if d < 0 || d > 100 {
		Throw(&Error{Name: "RangeError", Message: "toFixed() digits argument must be between 0 and 100"})
	}
	if math.IsNaN(x) || math.IsInf(x, 0) || math.Abs(x) >= 1e21 {
		return NumberToString(x)
	}
	if x == 0 {
		if d == 0 {
			return "0"
		}
		return "0." + strings.Repeat("0", d)
	}
	neg := x < 0
	abs := math.Abs(x)
	// Exact IEEE-754 decimal expansion rounded half-away-from-zero (ECMA-262 21.1.3.3).
	r := new(big.Rat).SetFloat64(abs)
	if d > 0 {
		scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(d)), nil)
		r.Mul(r, new(big.Rat).SetInt(scale))
	}
	q, rem := new(big.Int).QuoRem(r.Num(), r.Denom(), new(big.Int))
	rem2 := new(big.Int).Lsh(rem, 1)
	if rem2.Cmp(r.Denom()) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	s := q.String()
	if d > 0 {
		if len(s) <= d {
			s = strings.Repeat("0", d-len(s)+1) + s
		}
		s = s[:len(s)-d] + "." + s[len(s)-d:]
	}
	if neg {
		return "-" + s
	}
	return s
}

// NumberToStringRadix is Number.prototype.toString(radix).
func NumberToStringRadix(x float64, radix float64) string {
	r := int(radix)
	if r == 10 {
		return NumberToString(x)
	}
	if r < 2 || r > 36 {
		Throw(&Error{Name: "RangeError", Message: "toString() radix must be between 2 and 36"})
	}
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return NumberToString(x)
	}
	if x == 0 {
		return "0"
	}
	if math.Trunc(x) == x && math.Abs(x) <= 9007199254740991 {
		return strconv.FormatInt(int64(x), r)
	}
	return NumberToString(x)
}

// MathSign is Math.sign.
func MathSign(x float64) float64 {
	if math.IsNaN(x) || x == 0 {
		return x
	}
	if x > 0 {
		return 1
	}
	return -1
}

// MathRandom is Math.random.
func MathRandom() float64 { return rand.Float64() }

// ParseInt is the global parseInt for radix 10 or 16.
func ParseInt(s string, radix float64) float64 {
	t := strings.TrimSpace(s)
	sign := 1.0
	if strings.HasPrefix(t, "-") {
		sign, t = -1, t[1:]
	} else if strings.HasPrefix(t, "+") {
		t = t[1:]
	}
	r := int(radix)
	if r == 0 {
		r = 10
		if strings.HasPrefix(t, "0x") || strings.HasPrefix(t, "0X") {
			r, t = 16, t[2:]
		}
	}
	end := 0
	for end < len(t) {
		c := t[end]
		var d int
		switch {
		case c >= '0' && c <= '9':
			d = int(c - '0')
		case c >= 'a' && c <= 'z':
			d = int(c-'a') + 10
		case c >= 'A' && c <= 'Z':
			d = int(c-'A') + 10
		default:
			d = 99
		}
		if d >= r {
			break
		}
		end++
	}
	if end == 0 {
		return math.NaN()
	}
	v := 0.0
	for _, c := range t[:end] {
		d := strings.IndexRune("0123456789abcdefghijklmnopqrstuvwxyz", toLower(c))
		v = v*float64(r) + float64(d)
	}
	return sign * v
}

// ParseFloat is the global parseFloat / Number.parseFloat: parses the longest
// valid decimal floating-point prefix after leading whitespace.
func ParseFloat(s string) float64 {
	t := strings.TrimLeft(s, " \t\n\r\v\f\u00a0\ufeff")
	if t == "" {
		return math.NaN()
	}
	i := 0
	if t[i] == '+' || t[i] == '-' {
		i++
	}
	if strings.HasPrefix(t[i:], "Infinity") {
		if t[0] == '-' {
			return math.Inf(-1)
		}
		return math.Inf(1)
	}
	digits := 0
	for i < len(t) && t[i] >= '0' && t[i] <= '9' {
		i++
		digits++
	}
	if i < len(t) && t[i] == '.' {
		i++
		for i < len(t) && t[i] >= '0' && t[i] <= '9' {
			i++
			digits++
		}
	}
	if digits == 0 {
		return math.NaN()
	}
	end := i
	if i < len(t) && (t[i] == 'e' || t[i] == 'E') {
		j := i + 1
		if j < len(t) && (t[j] == '+' || t[j] == '-') {
			j++
		}
		expDigits := 0
		for j < len(t) && t[j] >= '0' && t[j] <= '9' {
			j++
			expDigits++
		}
		if expDigits > 0 {
			end = j
		}
	}
	f, err := strconv.ParseFloat(t[:end], 64)
	if err != nil {
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return f
		}
		return math.NaN()
	}
	return f
}

func toLower(c rune) rune {
	if c >= 'A' && c <= 'Z' {
		return c + 32
	}
	return c
}

func isNilPointer(v Value) bool {
	if v == nil {
		return false
	}
	switch x := v.(type) {
	case float64, string, bool, UndefinedType, NullType:
		return false
	case *Object:
		return x == nil
	case Ordered, goArray, mapCoreProvider, setCoreProvider, recordCoreProvider, *RegExp, *Date, *Bytes, *Error, *Symbol, *Proto:
		return (*[2]uintptr)(unsafe.Pointer(&v))[1] == 0
	}
	r := reflect.ValueOf(v)
	switch r.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Func, reflect.Interface:
		return r.IsNil()
	}
	return false
}

// MathHypot is Math.hypot(...values).
func MathHypot(vals ...float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	if len(vals) == 2 {
		return math.Hypot(vals[0], vals[1])
	}
	var sum float64
	for _, v := range vals {
		if math.IsInf(v, 0) {
			return math.Inf(1)
		}
		sum += v * v
	}
	return math.Sqrt(sum)
}

// isFuncValue reports whether v is a Go function of any signature.
func isFuncValue(v Value) bool { return reflect.ValueOf(v).Kind() == reflect.Func }

// funcIdentity is the identity of a function value held in an interface: the
// pointer to its closure object, which a copy of the value shares and a new
// closure (even of the same code) does not.
func funcIdentity(v Value) uintptr {
	return (*[2]uintptr)(unsafe.Pointer(&v))[1]
}
