package rt

import (
	"math"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"
)

// Strings are Go strings holding UTF-8. JavaScript measures and indexes them
// in UTF-16 code units, so these helpers convert positions; ASCII strings
// take the fast path.

func isASCII(s string) bool {
	if len(s) >= strCacheMin {
		return strInfoOf(s).ascii
	}
	return scanASCII(s)
}

func scanASCII(s string) bool {
	for len(s) >= 8 {
		w := uint64(s[0]) | uint64(s[1])<<8 | uint64(s[2])<<16 | uint64(s[3])<<24 |
			uint64(s[4])<<32 | uint64(s[5])<<40 | uint64(s[6])<<48 | uint64(s[7])<<56
		if w&0x8080808080808080 != 0 {
			return false
		}
		s = s[8:]
	}
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// Loops like `for (i < s.length) s.charCodeAt(i)` would rescan a string on
// every call; a long string's ASCII-ness and UTF-16 units are cached, keyed
// by its data pointer and length (Go strings are immutable).
const strCacheMin = 256

type strInfo struct {
	p     *byte
	n     int
	ascii bool
	n16   int                      // length in UTF-16 units
	u     atomic.Pointer[[]uint16] // UTF-16 units of a non-ASCII string, built on demand
}

// units is the string's UTF-16 units, built on first use.
func (c *strInfo) units(s string) []uint16 {
	if u := c.u.Load(); u != nil {
		return *u
	}
	u := unitsOf(s)
	c.u.Store(&u)
	return u
}

var strCacheLast atomic.Pointer[strInfo]
var strCache [16]atomic.Pointer[strInfo]
var strCacheNext atomic.Uint32

// Large strings (source texts) also stay in a bounded 2-generation map:
// a program working through many of them in turn would evict them from
// strCache and rescan each one on every return. On each GC cycle, cur shifts
// to prev and unused entries from prev are dropped so long-running programs
// (like a TUI) do not retain old strings or their backing buffers forever.
const (
	strBigMin      = 4096
	strBigMaxEntry = 8 << 20
	strBigMaxBytes = 32 << 20
)

var strBig struct {
	sync.Mutex
	cur   map[strKey]*strInfo
	prev  map[strKey]*strInfo
	bytes int // total length of strings in cur
	armed bool
}

type strKey struct {
	p *byte
	n int
}

func armStrBigSweep() {
	sentinel := new(byte)
	runtime.AddCleanup(sentinel, func(struct{}) {
		strBig.Lock()
		strBig.prev = strBig.cur
		strBig.cur = nil
		strBig.bytes = 0
		keep := len(strBig.prev) > 0
		strBig.armed = keep
		strBig.Unlock()
		if keep {
			armStrBigSweep()
		}
	}, struct{}{})
}

func strInfoOf(s string) *strInfo {
	p := unsafe.StringData(s)
	if c := strCacheLast.Load(); c != nil && c.n == len(s) && c.p == p {
		return c
	}
	for i := range strCache {
		if c := strCache[i].Load(); c != nil && c.n == len(s) && c.p == p {
			strCacheLast.Store(c)
			return c
		}
	}
	big := len(s) >= strBigMin && len(s) <= strBigMaxEntry
	if big {
		key := strKey{p, len(s)}
		strBig.Lock()
		c := strBig.cur[key]
		if c == nil && strBig.prev != nil {
			if c = strBig.prev[key]; c != nil {
				// Promote back to cur so active strings stay cached across GCs.
				if strBig.cur == nil || len(strBig.cur) >= 512 || strBig.bytes+len(s) > strBigMaxBytes {
					strBig.cur = map[strKey]*strInfo{}
					strBig.bytes = 0
				}
				strBig.cur[key] = c
				strBig.bytes += len(s)
			}
		}
		strBig.Unlock()
		if c != nil {
			strCache[strCacheNext.Add(1)%uint32(len(strCache))].Store(c)
			strCacheLast.Store(c)
			return c
		}
	}
	c := newStrInfo(s, p)
	if big {
		key := strKey{p, len(s)}
		strBig.Lock()
		if strBig.cur == nil || len(strBig.cur) >= 512 || strBig.bytes+len(s) > strBigMaxBytes {
			strBig.cur = map[strKey]*strInfo{}
			strBig.bytes = 0
		}
		if _, existed := strBig.cur[key]; !existed {
			strBig.cur[key] = c
			strBig.bytes += len(s)
		}
		needArm := !strBig.armed
		if needArm {
			strBig.armed = true
		}
		strBig.Unlock()
		if needArm {
			armStrBigSweep()
		}
	}
	strCache[strCacheNext.Add(1)%uint32(len(strCache))].Store(c)
	strCacheLast.Store(c)
	return c
}

func newStrInfo(s string, p *byte) *strInfo {
	c := &strInfo{p: p, n: len(s), ascii: scanASCII(s)}
	if c.ascii {
		c.n16 = len(s)
	} else {
		c.n16 = unitCount(s)
	}
	return c
}

// unitCount is the length of s in UTF-16 units.
func unitCount(s string) int {
	n := 0
	for i := 0; i < len(s); {
		u, size := unitLen(s[i:])
		n += u
		i += size
	}
	return n
}

// StrLen is the length property of a string.
func StrLen(s string) float64 {
	if len(s) >= strCacheMin {
		// A long string's units are cached: no rescan per read.
		return float64(strInfoOf(s).n16)
	}
	if scanASCII(s) {
		return float64(len(s))
	}
	return float64(unitCount(s))
}

func units(s string) []uint16 {
	if len(s) >= strCacheMin {
		if c := strInfoOf(s); !c.ascii {
			return c.units(s)
		}
	}
	return unitsOf(s)
}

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

// StrElem is s[i] as a dynamic value: the 1-code-unit string in range,
// or Undefined out of range (unlike charAt, which yields "").
func StrElem(s string, i float64) Value {
	if math.IsNaN(i) || i < 0 || i >= StrLen(s) || math.Trunc(i) != i {
		return Undefined
	}
	return StrSlice(s, i, i+1)
}

// StrIndexOf is String.prototype.indexOf.
func StrIndexOf(s, sub string, from ...float64) float64 {
	start := 0
	if len(from) > 0 {
		u := int(from[0])
		if u > 0 {
			if isASCII(s) {
				if u > len(s) {
					return -1
				}
				start = u
			} else {
				pos := 0
				for idx := 0; idx < len(s); {
					if pos >= u {
						start = idx
						break
					}
					n, size := unitLen(s[idx:])
					pos += n
					idx += size
					start = len(s)
				}
				if pos < u {
					return -1
				}
			}
		}
	}
	i := strings.Index(s[start:], sub)
	if i < 0 {
		return -1
	}
	return StrLen(s[:start+i])
}

// StrLastIndexOf is String.prototype.lastIndexOf.
func StrLastIndexOf(s, sub string, from ...float64) float64 {
	limit := len(s)
	if len(from) > 0 && from[0] == from[0] {
		u := int(from[0])
		if u < 0 {
			u = 0
		}
		if isASCII(s) {
			if u+len(sub) < limit {
				limit = u + len(sub)
			}
		} else {
			pos := 0
			bytePos := len(s)
			for idx := 0; idx < len(s); {
				if pos >= u {
					bytePos = idx
					break
				}
				n, size := unitLen(s[idx:])
				pos += n
				idx += size
			}
			if bytePos+len(sub) < limit {
				limit = bytePos + len(sub)
			}
		}
	}
	i := strings.LastIndex(s[:limit], sub)
	if i < 0 {
		return -1
	}
	return StrLen(s[:i])
}

// StrCharCodeAt is String.prototype.charCodeAt.
func StrCharCodeAt(s string, i float64) float64 {
	if len(s) == 0 {
		return nan()
	}
	n := 0
	if i == i { // NaN reads index 0
		if i <= -1 {
			return nan()
		}
		n = int(i)
	}
	if n == 0 && s[0] < utf8.RuneSelf {
		return float64(s[0])
	}
	if len(s) >= strCacheMin {
		if c := strCacheLast.Load(); c != nil && c.n == len(s) && c.p == unsafe.StringData(s) {
			if c.ascii {
				if uint(n) >= uint(len(s)) {
					return nan()
				}
				return float64(s[n])
			}
			u := c.units(s)
			if uint(n) >= uint(len(u)) {
				return nan()
			}
			return float64(u[n])
		}
	}
	return strCharCodeAtSlow(s, n)
}

//go:noinline
func strCharCodeAtSlow(s string, n int) float64 {
	if isASCII(s) {
		if uint(n) >= uint(len(s)) {
			return nan()
		}
		return float64(s[n])
	}
	u := units(s)
	if uint(n) >= uint(len(u)) {
		return nan()
	}
	return float64(u[n])
}

// StrCodePointAt is String.prototype.codePointAt.
func StrCodePointAt(s string, i float64) Value {
	if isASCII(s) {
		n := 0
		if i == i { // NaN reads index 0
			n = int(i)
		}
		if i < 0 || n >= len(s) {
			return Undefined
		}
		return BoxNum(float64(s[n]))
	}
	u := units(s)
	n := 0
	if i == i { // NaN reads index 0
		n = int(i)
	}
	if i < 0 || n >= len(u) {
		return Undefined
	}
	first := u[n]
	if first >= 0xD800 && first <= 0xDBFF && n+1 < len(u) {
		second := u[n+1]
		if second >= 0xDC00 && second <= 0xDFFF {
			return BoxNum(float64(utf16.DecodeRune(rune(first), rune(second))))
		}
	}
	return BoxNum(float64(first))
}

// StrFromCharCode is String.fromCharCode.
func StrFromCharCode(codes ...float64) string {
	u := make([]uint16, len(codes))
	for i, c := range codes {
		u[i] = uint16(ToInt32(c))
	}
	return fromUnits(u)
}

// StrFromCodePoint is String.fromCodePoint.
func StrFromCodePoint(codes ...float64) string {
	var b strings.Builder
	for _, c := range codes {
		if c < 0 || c > 0x10FFFF || float64(int(c)) != c {
			Throw(&Error{Name: "RangeError", Message: "Invalid code point " + NumberToString(c)})
		}
		b.WriteRune(rune(int(c)))
	}
	return b.String()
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
		return StrCat(fill, s)
	}
	return StrCat(s, fill)
}

// StrSplit is String.prototype.split with a string separator.
func StrSplit(s, sep string, limit ...float64) *Array[string] {
	hasLimit, lim := false, 0
	if len(limit) > 0 {
		hasLimit = true
		lim = int(ToUint32(limit[0]))
		if lim == 0 {
			return NewArray[string]()
		}
	}
	var out []string
	if sep == "" {
		u := units(s)
		out = make([]string, len(u))
		for i := range u {
			out[i] = fromUnits(u[i : i+1])
		}
	} else {
		out = strings.Split(s, sep)
	}
	if hasLimit && len(out) > lim {
		out = out[:lim]
	}
	return NewArray(out...)
}

// StrTrim is String.prototype.trim.
func StrTrim(s string) string { return strings.TrimSpace(s) }

// StrTrimStart is String.prototype.trimStart.
func StrTrimStart(s string) string { return strings.TrimLeftFunc(s, unicode.IsSpace) }

// StrTrimEnd is String.prototype.trimEnd.
func StrTrimEnd(s string) string { return strings.TrimRightFunc(s, unicode.IsSpace) }

// StrLocaleCompare implements String.prototype.localeCompare.
func StrLocaleCompare(a, b string) float64 {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

// StrChars splits a string into Unicode code point strings (for [...str] / for-of).
func StrChars(s string) []string {
	var out []string
	for i := 0; i < len(s); {
		_, n := decodeWTF8(s[i:])
		out = append(out, s[i:i+n])
		i += n
	}
	return out
}

// StringRaw is String.raw(template, ...substitutions).
func StringRaw(raw *Array[string], vals ...Value) string {
	if raw == nil || len(raw.Dense()) == 0 {
		return ""
	}
	var b strings.Builder
	for i, part := range raw.Items {
		b.WriteString(part)
		if i < len(vals) {
			b.WriteString(ToString(vals[i]))
		}
	}
	return b.String()
}

// StrReplaceFunc is String.prototype.replace / replaceAll with a string pattern and callback.
func StrReplaceFunc(s, pattern string, f func(groups []Value, offset float64, input string) string, all bool) string {
	if pattern == "" {
		if !all {
			return f([]Value{""}, 0, s) + s
		}
		u := units(s)
		var b strings.Builder
		for i := 0; i <= len(u); i++ {
			b.WriteString(f([]Value{""}, float64(i), s))
			if i < len(u) {
				b.WriteString(fromUnits(u[i : i+1]))
			}
		}
		return b.String()
	}
	var b strings.Builder
	pos := 0
	for {
		idx := strings.Index(s[pos:], pattern)
		if idx < 0 {
			b.WriteString(s[pos:])
			break
		}
		matchStart := pos + idx
		b.WriteString(s[pos:matchStart])
		b.WriteString(f([]Value{pattern}, StrLen(s[:matchStart]), s))
		pos = matchStart + len(pattern)
		if !all {
			b.WriteString(s[pos:])
			break
		}
	}
	return b.String()
}

func nan() float64 { return ToNumber(Undefined) }

// StrSubstr is String.prototype.substr(start, length).
func StrSubstr(s string, start float64, length ...float64) string {
	n := StrLen(s)
	if start != start {
		start = 0
	}
	start = math.Trunc(start)
	if start < 0 {
		start = math.Max(n+start, 0)
	}
	l := n - start
	if len(length) > 0 {
		l = length[0]
		if l != l {
			l = 0
		}
		l = math.Min(math.Max(math.Trunc(l), 0), n-start)
	}
	if start >= n || l <= 0 {
		return ""
	}
	return StrSlice(s, start, start+l)
}

// strMethod is String.prototype's method name called on s, for dynamic
// calls (CallMethod and string method values); false for a name it lacks.
func strMethod(s, name string, args []Value) (Value, bool) {
	num := func(i int) float64 { return ToNumber(argOr(args, i)) }
	str := func(i int) string { return ToString(argOr(args, i)) }
	// optNums are the numeric arguments from i on, up to the first
	// undefined one (an undefined trailing argument is an absent one).
	optNums := func(i int) []float64 {
		var out []float64
		for ; i < len(args) && !IsUndefined(args[i]); i++ {
			out = append(out, ToNumber(args[i]))
		}
		return out
	}
	optStrs := func(i int) []string {
		if i < len(args) && !IsUndefined(args[i]) {
			return []string{ToString(args[i])}
		}
		return nil
	}
	switch name {
	case "charCodeAt":
		return StrCharCodeAt(s, num(0)), true
	case "codePointAt":
		return StrCodePointAt(s, num(0)), true
	case "charAt":
		return StrCharAt(s, num(0)), true
	case "at":
		n := StrLen(s)
		i := num(0)
		if i != i {
			i = 0
		}
		i = math.Trunc(i)
		if i < 0 {
			i += n
		}
		if i < 0 || i >= n {
			return Undefined, true
		}
		return StrCharAt(s, i), true
	case "indexOf":
		return StrIndexOf(s, str(0), optNums(1)...), true
	case "lastIndexOf":
		return StrLastIndexOf(s, str(0), optNums(1)...), true
	case "substring":
		return StrSubstring(s, num(0), optNums(1)...), true
	case "substr":
		return StrSubstr(s, num(0), optNums(1)...), true
	case "slice":
		return StrSlice(s, optNums(0)...), true
	case "repeat":
		return StrRepeat(s, num(0)), true
	case "padStart":
		return StrPadStart(s, num(0), optStrs(1)...), true
	case "padEnd":
		return StrPadEnd(s, num(0), optStrs(1)...), true
	case "localeCompare":
		return StrLocaleCompare(s, str(0)), true
	case "normalize":
		return StrNormalize(s, optStrs(0)...), true
	case "concat":
		var b strings.Builder
		b.WriteString(s)
		for i := range args {
			b.WriteString(ToString(args[i]))
		}
		return b.String(), true
	case "includes":
		return StrIndexOf(s, str(0), optNums(1)...) >= 0, true
	case "startsWith":
		if p := optNums(1); len(p) > 0 {
			return strings.HasPrefix(StrSlice(s, p[0]), str(0)), true
		}
		return strings.HasPrefix(s, str(0)), true
	case "endsWith":
		if p := optNums(1); len(p) > 0 {
			return strings.HasSuffix(StrSlice(s, 0, p[0]), str(0)), true
		}
		return strings.HasSuffix(s, str(0)), true
	case "toLowerCase", "toLocaleLowerCase":
		return strings.ToLower(s), true
	case "toUpperCase", "toLocaleUpperCase":
		return strings.ToUpper(s), true
	case "trim":
		return StrTrim(s), true
	case "trimStart":
		return StrTrimStart(s), true
	case "trimEnd":
		return StrTrimEnd(s), true
	case "isWellFormed":
		return StrIsWellFormed(s), true
	case "toWellFormed":
		return StrToWellFormed(s), true
	case "toString", "valueOf":
		return s, true
	case "match", "search", "matchAll":
		re, ok := argOr(args, 0).(*RegExp)
		if !ok {
			return nil, false
		}
		switch name {
		case "match":
			return StrMatch(s, re), true
		case "search":
			return StrSearch(s, re), true
		}
		return StrMatchAll(s, re), true
	}
	return nil, false
}
