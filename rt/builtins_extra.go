package rt

import (
	"encoding/base64"
	"math"
	"math/big"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"
)

// GlobalThis is the JavaScript globalThis object.
var GlobalThis = NewObject()

// ObjectPrototype represents Object.prototype for `k in Object.prototype` checks.
var ObjectPrototype = NewObject(
	"constructor", true,
	"hasOwnProperty", true,
	"isPrototypeOf", true,
	"propertyIsEnumerable", true,
	"toLocaleString", true,
	"toString", true,
	"valueOf", true,
	"__proto__", true,
)

// ArrayPrototype represents Array.prototype.
var ArrayPrototype = NewObject(
	"constructor", true,
	"length", 0.0,
)

// ArrayConstructor represents the global Array value (with .prototype, .isArray, etc.).
var ArrayConstructor = NewObject(
	"name", "Array",
	"prototype", ArrayPrototype,
	"isArray", func(args ...Value) Value {
		if len(args) > 0 {
			return IsArray(args[0])
		}
		return false
	},
)

// ObjectConstructor represents the global Object value (with .prototype, .keys, etc.).
var ObjectConstructor = NewObject(
	"name", "Object",
	"prototype", ObjectPrototype,
	"keys", func(args ...Value) Value {
		if len(args) > 0 {
			return ObjectKeys(args[0])
		}
		return NewArray[string]()
	},
	"hasOwn", func(args ...Value) Value {
		if len(args) >= 2 {
			return ObjectHasOwn(args[0], args[1])
		}
		return false
	},
)

// DateParse implements Date.parse(str), returning epoch ms or NaN.
func DateParse(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return math.NaN()
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
		"2006-01-02",
		time.RFC1123,
		time.RFC1123Z,
		time.RFC822,
		time.RFC822Z,
		time.ANSIC,
		time.UnixDate,
		time.RubyDate,
		"Mon, 02 Jan 2006 15:04:05 GMT",
		"2006-01-02 15:04:05",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return float64(t.UnixMilli())
		}
	}
	return math.NaN()
}

// StrNormalize implements String.prototype.normalize(form?).
func StrNormalize(s string, form ...string) string {
	f := "NFC"
	if len(form) > 0 && form[0] != "" {
		f = form[0]
	}
	switch f {
	case "NFC":
		return norm.NFC.String(s)
	case "NFD":
		return norm.NFD.String(s)
	case "NFKC":
		return norm.NFKC.String(s)
	case "NFKD":
		return norm.NFKD.String(s)
	default:
		Throw(NewRangeError("The normalization form should be one of NFC, NFD, NFKC, NFKD."))
		return s
	}
}

// StrSplitReLimit implements str.split(re, limit).
func StrSplitReLimit(s string, re *RegExp, limit float64) *Array[string] {
	arr := StrSplitRe(s, re)
	lim := int(ToUint32(limit))
	if lim < len(arr.Items) {
		arr.Items = arr.Items[:lim]
	}
	return arr
}

// StrSplitAny implements str.split(sep, limit?) when sep is dynamic (string | RegExp).
func StrSplitAny(s string, sep Value, limit ...float64) *Array[string] {
	if re, ok := sep.(*RegExp); ok {
		if len(limit) > 0 {
			return StrSplitReLimit(s, re, limit[0])
		}
		return StrSplitRe(s, re)
	}
	if IsUndefined(sep) {
		return NewArray(s)
	}
	if len(limit) > 0 {
		return StrSplit(s, ToString(sep), limit[0])
	}
	return StrSplit(s, ToString(sep))
}

// Atob implements global atob(data).
func Atob(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' {
			return -1
		}
		return r
	}, s)
	if pad := len(s) % 4; pad != 0 {
		s += strings.Repeat("=", 4-pad)
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		Throw(NewError("InvalidCharacterError: " + err.Error()))
	}
	// atob returns a binary string (each byte -> code point U+0000..U+00FF).
	runes := make([]rune, len(b))
	for i, c := range b {
		runes[i] = rune(c)
	}
	return string(runes)
}

// Btoa implements global btoa(data).
func Btoa(s string) string {
	rs := []rune(s)
	b := make([]byte, len(rs))
	for i, r := range rs {
		if r > 0xFF {
			Throw(NewError("InvalidCharacterError: The string to be encoded contains characters outside of the Latin1 range."))
		}
		b[i] = byte(r)
	}
	return base64.StdEncoding.EncodeToString(b)
}

// EncodeURIComponent implements global encodeURIComponent(s).
func EncodeURIComponent(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '!' || c == '~' || c == '*' || c == '\'' || c == '(' || c == ')' {
			b.WriteByte(c)
		} else {
			const hex = "0123456789ABCDEF"
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0x0F])
		}
	}
	return b.String()
}

// DecodeURIComponent implements global decodeURIComponent(s).
func DecodeURIComponent(s string) string {
	out, err := url.PathUnescape(s)
	if err != nil {
		Throw(&Error{Name: "URIError", Message: "URI malformed"})
	}
	return out
}

// EncodeURI implements global encodeURI(s).
func EncodeURI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			strings.IndexByte(";/?:@&=+$,#-_.!~*'()", c) >= 0 {
			b.WriteByte(c)
		} else {
			const hex = "0123456789ABCDEF"
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0x0F])
		}
	}
	return b.String()
}

// DecodeURI implements global decodeURI(s).
func DecodeURI(s string) string {
	return DecodeURIComponent(s)
}

// WeakMap is a minimal JS WeakMap backed by OrderedMap.
type WeakMap[K any, V any] struct {
	m *OrderedMap[K, V]
}

func NewWeakMap[K any, V any]() *WeakMap[K, V] {
	return &WeakMap[K, V]{m: NewMap[K, V]()}
}

func (w *WeakMap[K, V]) Get(k K) V          { return w.m.Get(k) }
func (w *WeakMap[K, V]) GetValue(k K) Value { return w.m.GetValue(k) }
func (w *WeakMap[K, V]) Set(k K, v V) *WeakMap[K, V] {
	w.m.Set(k, v)
	return w
}
func (w *WeakMap[K, V]) Has(k K) bool    { return w.m.Has(k) }
func (w *WeakMap[K, V]) Delete(k K) bool { return w.m.Delete(k) }

// FinalizationRegistry is a minimal JS FinalizationRegistry stub.
type FinalizationRegistry[T any] struct {
	cb func(T)
}

func NewFinalizationRegistry[T any](cb func(T)) *FinalizationRegistry[T] {
	return &FinalizationRegistry[T]{cb: cb}
}

func (f *FinalizationRegistry[T]) Register(target Value, held T, token ...Value) {}
func (f *FinalizationRegistry[T]) Unregister(token Value) bool                   { return false }

// RecordFromDyn converts any dynamic object/struct/record into *Record[V].
func RecordFromDyn[V any](v Value, conv func(Value) V) *Record[V] {
	if IsNullish(v) {
		return nil
	}
	if r, ok := v.(*Record[V]); ok {
		return r
	}
	if o, ok := v.(*Object); ok {
		if r, ok := (*Record[V])(nil).viewObject(o).(*Record[V]); ok {
			return r
		}
	}
	if r, ok := (*Record[V])(nil).viewAny(v).(*Record[V]); ok {
		return r
	}
	out := NewRecord[V](nil, nil)
	for _, k := range ObjectKeysAny(v) {
		out.Set(k, conv(GetProp(v, k)))
	}
	switch v.(type) {
	case float64, string, bool:
		out.prim = v
		return out
	}
	out.fromArray = IsArray(v)
	if id := ObjectIdentity(v); id != nil {
		out.src = id
	} else if !out.fromArray {
		out.src = v
	}
	return out
}

// NewAggregateError constructs a JS AggregateError.
func NewAggregateError(errors Value, message ...string) *Error {
	msg := ""
	if len(message) > 0 {
		msg = message[0]
	}
	e := &Error{Name: "AggregateError", Message: msg, Cause: Undefined, Code: Undefined}
	e.SetField("errors", errors)
	return e
}

// NumberToPrecision implements Number.prototype.toPrecision(digits?).
func NumberToPrecision(n float64, digits ...float64) string {
	if len(digits) == 0 {
		return NumberToString(n)
	}
	if n != n || math.IsInf(n, 0) {
		return NumberToString(n)
	}
	p := int(digits[0])
	if p < 1 || p > 100 {
		Throw(&Error{Name: "RangeError", Message: "toPrecision() argument must be between 1 and 100"})
	}
	sign := ""
	if n < 0 {
		sign, n = "-", -n
	}
	var d string
	var e int
	if n == 0 {
		d, e = strings.Repeat("0", p), 0
	} else {
		d, e = roundDigits(n, p)
	}
	switch {
	case e < -6 || e >= p:
		m := d[:1]
		if p > 1 {
			m += "." + d[1:]
		}
		exp := "+"
		if e < 0 {
			exp, e = "-", -e
		}
		return sign + m + "e" + exp + strconv.Itoa(e)
	case e == p-1:
		return sign + d
	case e >= 0:
		return sign + d[:e+1] + "." + d[e+1:]
	default:
		return sign + "0." + strings.Repeat("0", -(e+1)) + d
	}
}

// roundDigits is x > 0 to p significant digits as JS rounds them (the
// exact value, a tie rounding up): the digits and the decimal exponent of
// the first.
func roundDigits(x float64, p int) (string, int) {
	// A float64 has at most 767 significant decimal digits: this is exact.
	t := new(big.Float).SetFloat64(x).Text('e', 800)
	i := strings.IndexByte(t, 'e')
	mant, exp := strings.Replace(t[:i], ".", "", 1), t[i+1:]
	e, _ := strconv.Atoi(exp)
	d := []byte(mant[:p])
	if mant[p] >= '5' {
		j := p - 1
		for ; j >= 0 && d[j] == '9'; j-- {
			d[j] = '0'
		}
		if j < 0 {
			d = append([]byte{'1'}, d[:p-1]...)
			e++
		} else {
			d[j]++
		}
	}
	return string(d), e
}

// NumberToLocaleString implements Number.prototype.toLocaleString(locales?,
// options?) as en-US formats it: digit groups, at most three fraction digits
// (minimumFractionDigits and maximumFractionDigits change that), rounding
// half away from zero on the shortest decimal form, as ICU does.
func NumberToLocaleString(n float64, args ...Value) string {
	switch {
	case n != n:
		return "NaN"
	case math.IsInf(n, 1):
		return "∞"
	case math.IsInf(n, -1):
		return "-∞"
	}
	minFrac, maxFrac := 0, 3
	if len(args) > 1 && !IsNullish(args[1]) {
		if v := GetProp(args[1], "minimumFractionDigits"); !IsNullish(v) {
			minFrac = int(ToNumber(v))
			if maxFrac < minFrac {
				maxFrac = minFrac
			}
		}
		if v := GetProp(args[1], "maximumFractionDigits"); !IsNullish(v) {
			maxFrac = int(ToNumber(v))
			if minFrac > maxFrac {
				minFrac = maxFrac
			}
		}
	}
	neg := n < 0 || n == 0 && math.Signbit(n)
	digits := strconv.FormatFloat(math.Abs(n), 'f', -1, 64)
	intPart, frac, _ := strings.Cut(digits, ".")
	if len(frac) > maxFrac {
		up := frac[maxFrac] >= '5'
		frac = frac[:maxFrac]
		if up {
			// Add one unit in the last kept place, carrying into the integer.
			all := []byte(intPart + frac)
			i := len(all) - 1
			for ; i >= 0 && all[i] == '9'; i-- {
				all[i] = '0'
			}
			if i < 0 {
				all = append([]byte{'1'}, all...)
			} else {
				all[i]++
			}
			intPart, frac = string(all[:len(all)-len(frac)]), string(all[len(all)-len(frac):])
		}
	}
	frac = strings.TrimRight(frac, "0")
	for len(frac) < minFrac {
		frac += "0"
	}
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	for i, c := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if frac != "" {
		b.WriteByte('.')
		b.WriteString(frac)
	}
	return b.String()
}

// WeakSet is a minimal JS WeakSet backed by OrderedSet.
type WeakSet[T any] struct {
	s *OrderedSet[T]
}

func NewWeakSet[T any]() *WeakSet[T]      { return &WeakSet[T]{s: NewSet[T]()} }
func (w *WeakSet[T]) Add(v T) *WeakSet[T] { w.s.Add(v); return w }
func (w *WeakSet[T]) Has(v T) bool        { return w.s.Has(v) }
func (w *WeakSet[T]) Delete(v T) bool     { return w.s.Delete(v) }

// StrReplaceReDyn implements str.replace(re, replacer) when replacer is dynamic.
func StrReplaceReDyn(s string, re *RegExp, rep Value) string {
	if str, ok := rep.(string); ok {
		return StrReplaceRe(s, re, str)
	}
	return StrReplaceReFunc(s, re, func(groups []Value, offset float64, input string) string {
		args := append(append([]Value(nil), groups...), offset, input)
		return ToString(CallDynamic(rep, args...))
	})
}

// AsyncIterValues yields values from any dynamic async iterable (or sync iterable).
func AsyncIterValues(v Value) *AsyncGenerator[Value] {
	return NewAsyncGenerator(func(yield func(Value)) {
		if IsNullish(v) {
			return
		}
		if g, ok := v.(*AsyncGenerator[Value]); ok {
			for {
				r := Await(g.Next())
				if r.Done {
					return
				}
				yield(r.Value)
			}
		}
		if g, ok := v.(interface {
			AsyncIterator() *AsyncGenerator[Value]
		}); ok {
			ag := g.AsyncIterator()
			for {
				r := Await(ag.Next())
				if r.Done {
					return
				}
				yield(r.Value)
			}
		}
		if g, ok := v.(interface {
			AsyncIterator() *AsyncGenerator[string]
		}); ok {
			ag := g.AsyncIterator()
			for {
				r := Await(ag.Next())
				if r.Done {
					return
				}
				yield(r.Value)
			}
		}
		if it, ok := dynIterOf(v, true); ok {
			defer it.closeDyn()
			for {
				x, ok := it.nextDyn()
				if !ok {
					return
				}
				yield(x)
			}
		}
		if HasMethod(v, "next") {
			for {
				res := CallMethod(v, "next")
				if ap, ok := res.(anyPromise); ok {
					res = AwaitAny(ap)
				}
				if Truthy(GetProp(res, "done")) {
					return
				}
				yield(GetProp(res, "value"))
			}
		}
		for _, item := range IterValues(v) {
			yield(item)
		}
	})
}

var builtinModules = map[string]func() Value{}

// RegisterBuiltinModule makes a Node built-in module available to require()
// (registered by the node:* runtime packages a program links).
func RegisterBuiltinModule(name string, load func() Value) { builtinModules[name] = load }

// BuiltinModule returns the module object of a linked Node built-in.
func BuiltinModule(name string) (Value, bool) {
	name = strings.TrimPrefix(name, "node:")
	if m, ok := loadedModules[name]; ok {
		return m, true
	}
	if load, ok := builtinModules[name]; ok {
		m := load()
		loadedModules[name] = m
		return m, true
	}
	return nil, false
}

// loadedModules are the built-in module objects made so far: one each, as
// require and import give the same object every time.
var loadedModules = map[string]Value{}

// ImportModule is import(specifier) of a module the program does not
// contain: a linked Node built-in resolves to its module object.
func ImportModule(specifier string) *Promise[Value] {
	if m, ok := BuiltinModule(specifier); ok {
		ns := NewObject("default", m)
		if o, ok := m.(*Object); ok {
			for _, k := range o.keys {
				ns.Put(k, o.Get(k))
			}
		}
		return PromiseResolve[Value](ns)
	}
	e := NewError("Cannot find module '" + specifier + "'")
	e.Code = "ERR_MODULE_NOT_FOUND"
	return PromiseReject[Value](e)
}

// ImportModuleAmong is import(specifier) of a computed specifier the
// converter traced to a set of program modules: pairs of a module's file URL
// and its loader. A .js specifier names its .ts source.
func ImportModuleAmong(specifier string, cands ...any) *Promise[Value] {
	norm := func(s string) string {
		s = strings.TrimPrefix(s, "file://")
		if i := strings.LastIndexByte(s, '.'); i > strings.LastIndexByte(s, '/') {
			s = s[:i]
		}
		return s
	}
	want := norm(specifier)
	for i := 0; i+1 < len(cands); i += 2 {
		if url, ok := cands[i].(string); ok && norm(url) == want {
			if load, ok := cands[i+1].(func() *Promise[Value]); ok {
				return load()
			}
		}
	}
	return ImportModule(specifier)
}

// Wrapper is a primitive boxed as an object (Object("x"), new String("x")):
// typeof "object", converting back to its primitive.
type Wrapper struct{ V Value }

func (w *Wrapper) JSString() string { return ToString(w.V) }

// ToObject is the global Object(v): a new empty object for null and
// undefined, a wrapper for a primitive, v itself for an object.
func ToObject(v Value) Value {
	v = unwrapOpt(v)
	switch v.(type) {
	case nil, UndefinedType, NullType:
		return NewObject()
	case string, float64, bool, *BigInt, *Symbol:
		return &Wrapper{V: v}
	}
	if isNilPointer(v) {
		return NewObject()
	}
	return v
}
