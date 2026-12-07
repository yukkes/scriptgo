package rt

import (
	"encoding/base64"
	"encoding/binary"
	"math"
	"math/big"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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

// ObjectFromEntries implements Object.fromEntries(iterable).
func ObjectFromEntries(entries Value) *Object {
	out := NewObject()
	for _, entry := range IterValues(entries) {
		pair := IterValues(entry)
		if len(pair) >= 2 {
			out.Put(ToString(pair[0]), pair[1])
		} else if len(pair) == 1 {
			out.Put(ToString(pair[0]), Undefined)
		}
	}
	return out
}

// ObjectHasOwn implements Object.hasOwn(obj, prop).
func ObjectHasOwn(obj Value, prop Value) bool {
	if IsNullish(obj) {
		return false
	}
	return HasProp(obj, ToString(prop))
}

// ObjectIs implements Object.is(a, b) (SameValue).
func ObjectIs(a, b Value) bool {
	if af, ok1 := a.(float64); ok1 {
		if bf, ok2 := b.(float64); ok2 {
			if math.IsNaN(af) && math.IsNaN(bf) {
				return true
			}
			if af == 0 && bf == 0 {
				return math.Signbit(af) == math.Signbit(bf)
			}
			return af == bf
		}
		return false
	}
	return StrictEquals(a, b)
}

// ObjectDefineProperty implements Object.defineProperty(target, prop, descriptor).
func ObjectDefineProperty(target Value, prop Value, desc Value) Value {
	if IsNullish(desc) {
		return target
	}
	k := ToString(prop)
	if HasProp(desc, "value") {
		SetProp(target, k, GetProp(desc, "value"))
		return target
	}
	if o, ok := target.(*Object); ok && (HasProp(desc, "get") || HasProp(desc, "set")) {
		var getFn func() Value
		var setFn func(Value)
		if g := GetProp(desc, "get"); !IsNullish(g) {
			getFn = func() Value { return CallDynamic(g) }
		}
		if s := GetProp(desc, "set"); !IsNullish(s) {
			setFn = func(v Value) { CallDynamic(s, v) }
		}
		o.DefineAccessor(k, getFn, setFn)
	}
	return target
}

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

// MathImul implements Math.imul(a, b).
func MathImul(a, b float64) float64 {
	return float64(int32(ToUint32(a) * ToUint32(b)))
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

// BigInt represents a JavaScript bigint value backed by *big.Int.
type BigInt struct {
	V *big.Int
}

func NewBigInt(s string) *BigInt {
	s = strings.TrimSuffix(strings.ReplaceAll(strings.TrimSpace(s), "_", ""), "n")
	v, ok := new(big.Int).SetString(s, 0)
	if !ok {
		Throw(NewSyntaxError("Cannot convert " + s + " to a BigInt"))
	}
	return &BigInt{V: v}
}

func BigIntFrom(v Value) *BigInt {
	switch x := v.(type) {
	case *BigInt:
		return &BigInt{V: new(big.Int).Set(x.V)}
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || math.Trunc(x) != x {
			Throw(NewRangeError("The number cannot be converted to a BigInt because it is not an integer"))
		}
		f := new(big.Float).SetFloat64(x)
		i, _ := f.Int(nil)
		return &BigInt{V: i}
	case bool:
		if x {
			return &BigInt{V: big.NewInt(1)}
		}
		return &BigInt{V: big.NewInt(0)}
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return &BigInt{V: big.NewInt(0)}
		}
		return NewBigInt(s)
	default:
		return NewBigInt(ToString(v))
	}
}

func (a *BigInt) JSString() string { return a.V.String() }
func (a *BigInt) ToNumber() float64 {
	f, _ := new(big.Float).SetInt(a.V).Float64()
	return f
}
func (a *BigInt) Add(b *BigInt) *BigInt { return &BigInt{V: new(big.Int).Add(a.V, b.V)} }
func (a *BigInt) Sub(b *BigInt) *BigInt { return &BigInt{V: new(big.Int).Sub(a.V, b.V)} }
func (a *BigInt) Mul(b *BigInt) *BigInt { return &BigInt{V: new(big.Int).Mul(a.V, b.V)} }
func (a *BigInt) Div(b *BigInt) *BigInt {
	if b.V.Sign() == 0 {
		Throw(NewRangeError("Division by zero"))
	}
	return &BigInt{V: new(big.Int).Quo(a.V, b.V)}
}
func (a *BigInt) Mod(b *BigInt) *BigInt {
	if b.V.Sign() == 0 {
		Throw(NewRangeError("Division by zero"))
	}
	return &BigInt{V: new(big.Int).Rem(a.V, b.V)}
}
func (a *BigInt) Pow(b *BigInt) *BigInt {
	if b.V.Sign() < 0 {
		Throw(NewRangeError("Exponent must be positive"))
	}
	return &BigInt{V: new(big.Int).Exp(a.V, b.V, nil)}
}
func (a *BigInt) Neg() *BigInt             { return &BigInt{V: new(big.Int).Neg(a.V)} }
func (a *BigInt) BitAnd(b *BigInt) *BigInt { return &BigInt{V: new(big.Int).And(a.V, b.V)} }
func (a *BigInt) BitOr(b *BigInt) *BigInt  { return &BigInt{V: new(big.Int).Or(a.V, b.V)} }
func (a *BigInt) BitXor(b *BigInt) *BigInt { return &BigInt{V: new(big.Int).Xor(a.V, b.V)} }
func (a *BigInt) Lsh(b *BigInt) *BigInt    { return &BigInt{V: new(big.Int).Lsh(a.V, uint(b.V.Uint64()))} }
func (a *BigInt) Rsh(b *BigInt) *BigInt    { return &BigInt{V: new(big.Int).Rsh(a.V, uint(b.V.Uint64()))} }
func (a *BigInt) Cmp(b *BigInt) int        { return a.V.Cmp(b.V) }
func (a *BigInt) Eq(b *BigInt) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.V.Cmp(b.V) == 0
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

// ArrayBuffer / SharedArrayBuffer / DataView / Int32Array support.
type SharedArrayBuffer struct {
	Data []byte
}

func NewSharedArrayBuffer(byteLength float64) *SharedArrayBuffer {
	n := int(byteLength)
	if n < 0 {
		n = 0
	}
	return &SharedArrayBuffer{Data: make([]byte, n)}
}

func (s *SharedArrayBuffer) ByteLength() float64 { return float64(len(s.Data)) }

type Int32Array struct {
	buf  []byte
	data []int32
}

func NewInt32Array(src Value) *Int32Array {
	switch x := src.(type) {
	case *SharedArrayBuffer:
		return &Int32Array{buf: x.Data, data: make([]int32, len(x.Data)/4)}
	case *Bytes:
		return &Int32Array{buf: x.Data, data: make([]int32, len(x.Data)/4)}
	case float64:
		n := int(x)
		if n < 0 {
			n = 0
		}
		return &Int32Array{buf: make([]byte, n*4), data: make([]int32, n)}
	}
	return &Int32Array{}
}

func (a *Int32Array) Length() float64 { return float64(len(a.data)) }
func (a *Int32Array) At(i float64) float64 {
	idx := int(i)
	if idx < 0 || idx >= len(a.data) {
		return 0
	}
	return float64(atomic.LoadInt32(&a.data[idx]))
}
func (a *Int32Array) Set(i float64, v float64) {
	idx := int(i)
	if idx >= 0 && idx < len(a.data) {
		iv := int32(v)
		atomic.StoreInt32(&a.data[idx], iv)
		if idx*4+4 <= len(a.buf) {
			binary.LittleEndian.PutUint32(a.buf[idx*4:], uint32(iv))
		}
	}
}

func AtomicsStore(arr *Int32Array, idx float64, val float64) float64 {
	if arr != nil {
		arr.Set(idx, val)
	}
	return val
}

func AtomicsLoad(arr *Int32Array, idx float64) float64 {
	if arr != nil {
		return arr.At(idx)
	}
	return 0
}

type DataView struct {
	Data       []byte
	ByteOffset int
	ByteLength int
}

func NewDataView(buf Value, byteOffset ...float64) *DataView {
	var data []byte
	switch b := buf.(type) {
	case *Bytes:
		data = b.Data
	case *SharedArrayBuffer:
		data = b.Data
	}
	off := 0
	if len(byteOffset) > 0 {
		off = int(byteOffset[0])
	}
	length := len(data) - off
	if len(byteOffset) > 1 {
		length = int(byteOffset[1])
	}
	if off < 0 {
		off = 0
	}
	if length < 0 || off+length > len(data) {
		length = len(data) - off
	}
	return &DataView{Data: data, ByteOffset: off, ByteLength: length}
}

func (d *DataView) GetUint8(offset float64) float64 {
	i := d.ByteOffset + int(offset)
	if i < 0 || i >= len(d.Data) {
		return 0
	}
	return float64(d.Data[i])
}

func (d *DataView) GetUint16(offset float64, littleEndian ...bool) float64 {
	i := d.ByteOffset + int(offset)
	if i < 0 || i+2 > len(d.Data) {
		return 0
	}
	if len(littleEndian) > 0 && littleEndian[0] {
		return float64(binary.LittleEndian.Uint16(d.Data[i:]))
	}
	return float64(binary.BigEndian.Uint16(d.Data[i:]))
}

func (d *DataView) GetUint32(offset float64, littleEndian ...bool) float64 {
	i := d.ByteOffset + int(offset)
	if i < 0 || i+4 > len(d.Data) {
		return 0
	}
	if len(littleEndian) > 0 && littleEndian[0] {
		return float64(binary.LittleEndian.Uint32(d.Data[i:]))
	}
	return float64(binary.BigEndian.Uint32(d.Data[i:]))
}

func (d *DataView) GetInt32(offset float64, littleEndian ...bool) float64 {
	i := d.ByteOffset + int(offset)
	if i < 0 || i+4 > len(d.Data) {
		return 0
	}
	if len(littleEndian) > 0 && littleEndian[0] {
		return float64(int32(binary.LittleEndian.Uint32(d.Data[i:])))
	}
	return float64(int32(binary.BigEndian.Uint32(d.Data[i:])))
}

func (d *DataView) SetUint32(offset float64, val float64, littleEndian ...bool) {
	i := d.ByteOffset + int(offset)
	if i < 0 || i+4 > len(d.Data) {
		return
	}
	if len(littleEndian) > 0 && littleEndian[0] {
		binary.LittleEndian.PutUint32(d.Data[i:], uint32(val))
	} else {
		binary.BigEndian.PutUint32(d.Data[i:], uint32(val))
	}
}

func (d *DataView) SetBigUint64(offset float64, val *BigInt, littleEndian ...bool) {
	i := d.ByteOffset + int(offset)
	if i < 0 || i+8 > len(d.Data) || val == nil {
		return
	}
	u := val.V.Uint64()
	if len(littleEndian) > 0 && littleEndian[0] {
		binary.LittleEndian.PutUint64(d.Data[i:], u)
	} else {
		binary.BigEndian.PutUint64(d.Data[i:], u)
	}
}

var typeProtos sync.Map

func typeProto(t reflect.Type) *Object {
	if p, ok := typeProtos.Load(t); ok {
		return p.(*Object)
	}
	p, _ := typeProtos.LoadOrStore(t, NewObject())
	return p.(*Object)
}

// ObjectGetPrototypeOf implements Object.getPrototypeOf(v).
func ObjectGetPrototypeOf(v Value) Value {
	if IsNullish(v) {
		return Null
	}
	switch x := v.(type) {
	case *Object:
		if x == ObjectPrototype {
			return Null
		}
		return ObjectPrototype
	case *Bytes, *Date, *RegExp, *Error, *AbortSignal, *AbortController:
		return typeProto(reflect.TypeOf(v))
	}
	if _, ok := v.(goArray); ok {
		return ArrayPrototype
	}
	if _, ok := v.(*MatchArray); ok {
		return ArrayPrototype
	}
	if _, ok := v.(Methods); ok {
		return typeProto(reflect.TypeOf(v))
	}
	if _, ok := v.(mapCoreProvider); ok {
		return typeProto(reflect.TypeOf(v))
	}
	if _, ok := v.(setCoreProvider); ok {
		return typeProto(reflect.TypeOf(v))
	}
	if rv := reflect.ValueOf(v); rv.Kind() == reflect.Pointer && !rv.IsNil() && rv.Elem().Kind() == reflect.Struct {
		return ObjectPrototype
	}
	return Null
}

// ArrayEntries implements Array.prototype.entries().
func ArrayEntries[T any](a *Array[T]) *Iter[*Array[Value]] {
	if a == nil {
		return NewIter[*Array[Value]](nil)
	}
	a.dense()
	out := make([]*Array[Value], len(a.Items))
	for i, v := range a.Items {
		var val Value = v
		if a.holes != nil && a.holes.has(i) {
			val = Undefined
		}
		out[i] = NewArray[Value](float64(i), val)
	}
	return NewIter(out)
}

// ArrayFindLast implements Array.prototype.findLast(pred).
func ArrayFindLast[T any](a *Array[T], pred func(T, float64) bool) Value {
	if a == nil {
		return Undefined
	}
	a.dense()
	for i := len(a.Items) - 1; i >= 0; i-- {
		if pred(a.Items[i], float64(i)) {
			if a.holes != nil && a.holes.has(i) {
				return Undefined
			}
			return a.Items[i]
		}
	}
	return Undefined
}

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

// ObjectDefineProperties implements Object.defineProperties(obj, props).
func ObjectDefineProperties(target Value, props Value) Value {
	for _, k := range ObjectKeysAny(props) {
		ObjectDefineProperty(target, k, GetProp(props, k))
	}
	return target
}

// ObjectIsFrozen implements Object.isFrozen(obj).
func ObjectIsFrozen(v Value) bool { return false }

// ObjectGetOwnPropertyDescriptor is Object.getOwnPropertyDescriptor(v, key):
// preserves accessor descriptors on *Object without invoking their getters,
// returns a data descriptor otherwise, or undefined when v has no such property.
func ObjectGetOwnPropertyDescriptor(v Value, key Value) Value {
	k := ToString(key)
	if IsNullish(v) || !HasProp(v, k) {
		return Undefined
	}
	if o, ok := v.(*Object); ok {
		if raw, exists := o.Slot(k); exists {
			if acc, isAcc := raw.(*accessorProp); isAcc && !acc.isVar {
				var getV Value = Undefined
				var setV Value = Undefined
				if acc.get != nil {
					getV = func(...Value) Value { return acc.get() }
				}
				if acc.set != nil {
					setV = func(args ...Value) Value {
						var arg Value = Undefined
						if len(args) > 0 {
							arg = args[0]
						}
						acc.set(arg)
						return Undefined
					}
				}
				return NewObject("get", getV, "set", setV, "enumerable", true, "configurable", true)
			}
		}
	}
	return NewObject("value", GetProp(v, k), "writable", true, "enumerable", true, "configurable", true)
}

func ObjectGetOwnPropertyDescriptors(v Value) *Object {
	out := NewObject()
	for _, k := range ObjectKeysAny(v) {
		out.Put(k, ObjectGetOwnPropertyDescriptor(v, k))
	}
	return out
}

// Uint16Array is a minimal JS Uint16Array.
type Uint16Array struct {
	Data []uint16
}

func NewUint16Array(arg ...Value) *Uint16Array {
	if len(arg) == 0 {
		return &Uint16Array{}
	}
	if n, ok := arg[0].(float64); ok {
		sz := int(n)
		if sz < 0 {
			sz = 0
		}
		return &Uint16Array{Data: make([]uint16, sz)}
	}
	raw := IterValues(arg[0])
	out := make([]uint16, len(raw))
	for i, v := range raw {
		out[i] = uint16(ToNumber(v))
	}
	return &Uint16Array{Data: out}
}

func (u *Uint16Array) Length() float64 { return float64(len(u.Data)) }
func (u *Uint16Array) At(i float64) float64 {
	idx := int(i)
	if idx < 0 || idx >= len(u.Data) {
		return 0
	}
	return float64(u.Data[idx])
}
func (u *Uint16Array) Set(i float64, v float64) {
	idx := int(i)
	if idx >= 0 && idx < len(u.Data) {
		u.Data[idx] = uint16(v)
	}
}

// Blob is a minimal Web/Node Blob container.
type Blob struct {
	Data []byte
	Type string
	Size float64
}

func NewBlob(parts ...Value) *Blob {
	var data []byte
	if len(parts) > 0 && !IsNullish(parts[0]) {
		for _, p := range IterValues(parts[0]) {
			switch x := p.(type) {
			case string:
				data = append(data, x...)
			case *Bytes:
				if x != nil {
					data = append(data, x.Data...)
				}
			case *Blob:
				if x != nil {
					data = append(data, x.Data...)
				}
			default:
				data = append(data, ToString(p)...)
			}
		}
	}
	typ := ""
	if len(parts) > 1 && !IsNullish(parts[1]) {
		if t := GetProp(parts[1], "type"); !IsNullish(t) {
			typ = ToString(t)
		}
	}
	return &Blob{Data: data, Type: typ, Size: float64(len(data))}
}

func (b *Blob) Text() *Promise[string] { return PromiseResolve(DecodeUTF8(b.Data)) }
func (b *Blob) ArrayBuffer() *Promise[*Bytes] {
	return PromiseResolve(BytesFromSlice(append([]byte(nil), b.Data...), false))
}
func (b *Blob) Bytes() *Promise[*Bytes] { return b.ArrayBuffer() }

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

// ArrayLastIndexOf implements Array.prototype.lastIndexOf(val, fromIndex?).
func ArrayLastIndexOf[T any](a *Array[T], val T, from ...float64) float64 {
	a.dense()
	if a == nil || len(a.Items) == 0 {
		return -1
	}
	start := len(a.Items) - 1
	if len(from) > 0 {
		start = int(from[0])
		if start < 0 {
			start += len(a.Items)
		}
		if start >= len(a.Items) {
			start = len(a.Items) - 1
		}
	}
	for i := start; i >= 0; i-- {
		if a.holes != nil && a.holes.has(i) {
			continue
		}
		if StrictEquals(a.Items[i], val) {
			return float64(i)
		}
	}
	return -1
}

// WeakSet is a minimal JS WeakSet backed by OrderedSet.
type WeakSet[T any] struct {
	s *OrderedSet[T]
}

func NewWeakSet[T any]() *WeakSet[T]      { return &WeakSet[T]{s: NewSet[T]()} }
func (w *WeakSet[T]) Add(v T) *WeakSet[T] { w.s.Add(v); return w }
func (w *WeakSet[T]) Has(v T) bool        { return w.s.Has(v) }
func (w *WeakSet[T]) Delete(v T) bool     { return w.s.Delete(v) }

// Float32Array is a minimal JS Float32Array.
type Float32Array struct {
	Data []float32
}

func NewFloat32Array(arg ...Value) *Float32Array {
	if len(arg) == 0 {
		return &Float32Array{}
	}
	if n, ok := arg[0].(float64); ok {
		sz := int(n)
		if sz < 0 {
			sz = 0
		}
		return &Float32Array{Data: make([]float32, sz)}
	}
	raw := IterValues(arg[0])
	out := make([]float32, len(raw))
	for i, v := range raw {
		out[i] = float32(ToNumber(v))
	}
	return &Float32Array{Data: out}
}

func (f *Float32Array) Length() float64 { return float64(len(f.Data)) }
func (f *Float32Array) At(i float64) float64 {
	idx := int(i)
	if idx < 0 || idx >= len(f.Data) {
		return 0
	}
	return float64(f.Data[idx])
}
func (f *Float32Array) Set(i float64, v float64) {
	idx := int(i)
	if idx >= 0 && idx < len(f.Data) {
		f.Data[idx] = float32(v)
	}
}
// Fill is fill(value, start?, end?).
func (f *Float32Array) Fill(v float64, bounds ...float64) *Float32Array {
	start, end := fillRange(len(f.Data), bounds)
	fv := float32(v)
	for i := start; i < end; i++ {
		f.Data[i] = fv
	}
	return f
}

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

// NewProxy returns a minimal JS Proxy wrapper (forwarding property access via handler traps when present).
type Proxy struct {
	Target  Value
	Handler Value
}

func NewProxy(target, handler Value) *Proxy {
	return &Proxy{Target: target, Handler: handler}
}

func (p *Proxy) GetField(name string) (Value, bool) {
	if !IsNullish(p.Handler) && HasProp(p.Handler, "get") {
		trap := GetProp(p.Handler, "get")
		if !IsNullish(trap) {
			return CallDynamic(trap, p.Target, name, p), true
		}
	}
	return GetProp(p.Target, name), true
}

// selfKey is a property name no program uses: reading it gives the value
// itself, so a Proxy whose get trap forwards to an object (Pi's theme
// proxy) yields that object.
const selfKey = "\x00scriptgo:self"

// ViewAs is the object behind the proxy, for a typed view (rt.As).
func (p *Proxy) ViewAs(zero any) (Value, bool) {
	v, _ := p.GetField(selfKey)
	if IsNullish(v) || v == Value(p) {
		return nil, false
	}
	return v, true
}

func (p *Proxy) SetField(name string, v Value) bool {
	if !IsNullish(p.Handler) && HasProp(p.Handler, "set") {
		trap := GetProp(p.Handler, "set")
		if !IsNullish(trap) {
			return Truthy(CallDynamic(trap, p.Target, name, v, p))
		}
	}
	SetProp(p.Target, name, v)
	return true
}

// ArrayAt implements Array.prototype.at(index).
func ArrayAt[T any](a *Array[T], idx float64) Value {
	if a == nil {
		return Undefined
	}
	a.dense()
	i := int(idx)
	if i < 0 {
		i += len(a.Items)
	}
	if i < 0 || i >= len(a.Items) {
		return Undefined
	}
	if a.holes != nil && a.holes.has(i) {
		return Undefined
	}
	return a.Items[i]
}

// ArrayFlat implements Array.prototype.flat(depth?).
func ArrayFlat[T any](a *Array[T], depth ...float64) *Array[Value] {
	d := 1
	if len(depth) > 0 {
		if math.IsInf(depth[0], 1) {
			d = 1 << 20
		} else {
			d = int(depth[0])
		}
	}
	var out []Value
	var flatten func(items []Value, rem int)
	flatten = func(items []Value, rem int) {
		for _, v := range items {
			if rem > 0 {
				if vals, ok := presentArrayValues(v); ok {
					flatten(vals, rem-1)
					continue
				}
			}
			out = append(out, v)
		}
	}
	if a != nil {
		if vals, ok := presentArrayValues(a); ok {
			flatten(vals, d)
		}
	}
	return &Array[Value]{Items: out}
}

// ObjectKeysAny returns own keys of any JS object/record/array/struct for for..in.
func ObjectKeysAny(v Value) []string {
	if IsNullish(v) {
		return nil
	}
	switch x := v.(type) {
	case *Object:
		return x.Keys().Items
	case interface{ inspectRecord() ([]string, []Value) }:
		ks, _ := x.inspectRecord()
		return ks
	case Inspectable:
		_, ks, _ := x.InspectFields()
		return ks
	case Ordered:
		_, ks, _ := structInspect(x)
		return ks
	case goArray:
		ks := arrayOwnIndexKeys(x)
		// Then the properties added to the array (arr.pos = 1).
		return append(ks, expandoKeys(x)...)
	case *MatchArray:
		n := len(x.Items)
		ks := make([]string, n)
		for i := 0; i < n; i++ {
			ks[i] = NumberToString(float64(i))
		}
		return append(ks, expandoKeys(x)...)
	case *Bytes:
		n := len(x.Data)
		ks := make([]string, n)
		for i := 0; i < n; i++ {
			ks[i] = NumberToString(float64(i))
		}
		return ks
	case string:
		n := int(StrLen(x))
		ks := make([]string, n)
		for i := 0; i < n; i++ {
			ks[i] = NumberToString(float64(i))
		}
		return ks
	}
	return nil
}

// reflectNS is the global Reflect object, used dynamically.
type reflectNS struct{}

// Reflect is the global Reflect namespace.
var Reflect = &reflectNS{}

func (*reflectNS) HasMethod(name string) bool {
	switch name {
	case "get", "set", "has", "ownKeys", "apply", "deleteProperty", "getPrototypeOf", "defineProperty", "construct":
		return true
	}
	return false
}

func (*reflectNS) CallMethod(name string, args ...Value) (Value, bool) {
	arg := func(i int) Value {
		if i < len(args) {
			return args[i]
		}
		return Undefined
	}
	switch name {
	case "get":
		return GetIndex(arg(0), arg(1)), true
	case "construct":
		// A class value is its constructor function.
		return CallDynamic(arg(0), IterValues(arg(1))...), true
	case "set":
		SetIndex(arg(0), arg(1), arg(2))
		return true, true
	case "has":
		return HasProp(arg(0), ToString(arg(1))), true
	case "ownKeys":
		return NewArray(ToValues(ObjectKeys(arg(0)).Items)...), true
	case "apply":
		return CallDynamic(arg(0), IterValues(arg(2))...), true
	case "deleteProperty":
		return DeleteProp(arg(0), ToString(arg(1))), true
	case "getPrototypeOf":
		return Null, true
	case "defineProperty":
		SetProp(arg(0), ToString(arg(1)), GetProp(arg(2), "value"))
		return true, true
	}
	return nil, false
}

// IsArrayBufferView is ArrayBuffer.isView(v): typed arrays and DataViews.
func IsArrayBufferView(v Value) bool {
	switch v.(type) {
	case *Bytes, *Int32Array, *Float32Array, *Uint16Array, *DataView:
		return true
	}
	return false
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
