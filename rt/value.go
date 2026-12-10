// Package rt is the runtime that generated Go code calls. Typed TypeScript
// values compile to plain Go values (float64, string, bool, struct pointers);
// a value whose type the generator does not trust is a Value, and every
// operation on it is one call into this package.
package rt

import (
	"math"
	"math/big"
	"math/bits"
	"strings"
	"sync/atomic"
	"unsafe"
)

// Value is a JavaScript value held without a static type. Its dynamic type is
// one of: UndefinedType, NullType, bool, float64, string, *Object, *Array[Value],
// *Map[Value, Value], Func, or a pointer to a generated class struct.
type Value = any

// UndefinedType is the type of undefined.
type UndefinedType struct{}

// NullType is the type of null.
type NullType struct{}

// Undefined and Null are the two JavaScript nullish values.
var (
	Undefined Value = UndefinedType{}
	Null      Value = NullType{}
)

// Func is a function held as a dynamic value. this is Undefined for a plain call.
type Func func(this Value, args ...Value) Value

func unwrapOpt(v Value) Value {
	if o, ok := v.(optValuer); ok {
		return o.OptValue()
	}
	return v
}

// IsNullish reports whether v is undefined or null. A nil interface or nil
// pointer counts as undefined.
func IsNullish(v Value) bool {
	if (*ifaceHeader)(unsafe.Pointer(&v)).data == nil {
		return true
	}
	switch x := v.(type) {
	case UndefinedType, NullType:
		return true
	case string, float64, bool, *Object:
		return false
	case Opt[string]:
		return !x.Ok
	case Opt[float64]:
		return !x.Ok
	case Opt[bool]:
		return !x.Ok
	case Ordered, goArray, mapCoreProvider, setCoreProvider:
		return false
	case optValuer:
		return IsNullish(x.OptValue())
	}
	return isNilPointer(v)
}

// Truthy is ToBoolean.
func Truthy(v Value) bool {
	if (*ifaceHeader)(unsafe.Pointer(&v)).data == nil {
		return false
	}
	switch x := v.(type) {
	case UndefinedType, NullType:
		return false
	case bool:
		return x
	case float64:
		return x != 0 && x == x
	case string:
		return x != ""
	case *Object:
		return true
	case Opt[string]:
		return x.Ok && x.V != ""
	case Opt[float64]:
		return x.Ok && x.V != 0 && x.V == x.V
	case Opt[bool]:
		return x.Ok && x.V
	case Ordered, goArray, mapCoreProvider, setCoreProvider:
		return true
	case optValuer:
		return Truthy(x.OptValue())
	}
	return !isNilPointer(v)
}

// TypeOf is the typeof operator.
func TypeOf(v Value) string {
	switch x := v.(type) {
	case nil, UndefinedType:
		return "undefined"
	case NullType:
		return "object"
	case bool:
		return "boolean"
	case float64:
		return "number"
	case string:
		return "string"
	case *Symbol:
		return "symbol"
	case *BigInt:
		return "bigint"
	case Func:
		return "function"
	case optValuer:
		return TypeOf(x.OptValue())
	}
	if isNilPointer(v) {
		return "undefined"
	}
	if isFuncValue(v) {
		return "function"
	}
	if _, ok := v.(Callable); ok {
		return "function"
	}
	return "object"
}

// ToNumber is the ToNumber abstract operation for the values this runtime holds.
func ToNumber(v Value) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case nil, UndefinedType:
		return math.NaN()
	case NullType:
		return 0
	case bool:
		if x {
			return 1
		}
		return 0
	case string:
		return StringToNumber(x)
	case *Date:
		return x.GetTime()
	case *BigInt:
		if x != nil && x.V != nil {
			f, _ := new(big.Float).SetInt(x.V).Float64()
			return f
		}
		return 0
	case optValuer:
		return ToNumber(x.OptValue())
	}
	return math.NaN()
}

// relCmp compares two dynamic JS values for <, <=, >, >=.
// ok is false when the comparison is undefined (e.g. NaN), so all 4 operators return false.
func relCmp(a, b Value) (int, bool) {
	a, b = unwrapOpt(a), unwrapOpt(b)
	if sa, ok := a.(string); ok {
		if sb, ok := b.(string); ok {
			if sa < sb {
				return -1, true
			}
			if sa > sb {
				return 1, true
			}
			return 0, true
		}
	}
	_, ab := a.(*BigInt)
	_, bb := b.(*BigInt)
	if ab || bb {
		return relCmpBigInt(a, b)
	}
	fa, fb := ToNumber(a), ToNumber(b)
	if math.IsNaN(fa) || math.IsNaN(fb) {
		return 0, false
	}
	if fa < fb {
		return -1, true
	}
	if fa > fb {
		return 1, true
	}
	return 0, true
}

func relCmpBigInt(a, b Value) (int, bool) {
	ba, okA := a.(*BigInt)
	bb, okB := b.(*BigInt)
	if okA && okB {
		if ba == nil || ba.V == nil || bb == nil || bb.V == nil {
			return 0, false
		}
		return ba.V.Cmp(bb.V), true
	}
	if okA {
		if ba == nil || ba.V == nil {
			return 0, false
		}
		if s, ok := b.(string); ok {
			bi, ok := parseBigIntString(s)
			if !ok {
				return 0, false
			}
			return ba.V.Cmp(bi), true
		}
		fb := ToNumber(b)
		return cmpBigIntFloat(ba.V, fb)
	}
	if bb == nil || bb.V == nil {
		return 0, false
	}
	if s, ok := a.(string); ok {
		bi, ok := parseBigIntString(s)
		if !ok {
			return 0, false
		}
		return bi.Cmp(bb.V), true
	}
	fa := ToNumber(a)
	c, ok := cmpBigIntFloat(bb.V, fa)
	return -c, ok
}

func cmpBigIntFloat(bi *big.Int, f float64) (int, bool) {
	if math.IsNaN(f) {
		return 0, false
	}
	if math.IsInf(f, 1) {
		return -1, true
	}
	if math.IsInf(f, -1) {
		return 1, true
	}
	rb := new(big.Rat).SetInt(bi)
	rf := new(big.Rat).SetFloat64(f)
	if rf == nil {
		return 0, false
	}
	return rb.Cmp(rf), true
}

func parseBigIntString(s string) (*big.Int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return big.NewInt(0), true
	}
	v, ok := new(big.Int).SetString(s, 0)
	return v, ok
}

// RelLt implements a < b on dynamic JS values (including BigInt and strings).
func RelLt(a, b Value) bool { c, ok := relCmp(a, b); return ok && c < 0 }

// RelLe implements a <= b on dynamic JS values (including BigInt and strings).
func RelLe(a, b Value) bool { c, ok := relCmp(a, b); return ok && c <= 0 }

// RelGt implements a > b on dynamic JS values (including BigInt and strings).
func RelGt(a, b Value) bool { c, ok := relCmp(a, b); return ok && c > 0 }

// RelGe implements a >= b on dynamic JS values (including BigInt and strings).
func RelGe(a, b Value) bool { c, ok := relCmp(a, b); return ok && c >= 0 }

// ToString is the ToString abstract operation.
// AsString is a dynamic value typed as a string held in a Go string. A
// nullish value there (behind a non-null assertion or a loose type) becomes
// "", which stays falsy as the value was, where ToString would make it the
// truthy "undefined".
func AsString(v Value) string {
	switch x := unwrapOpt(v).(type) {
	case string:
		return x
	case nil, UndefinedType, NullType:
		return ""
	}
	if isNilPointer(v) {
		return ""
	}
	return ToString(v)
}

func ToString(v Value) string {
	v = unwrapOpt(v)
	if isNilPointer(v) {
		return "undefined"
	}
	switch x := v.(type) {
	case nil, UndefinedType:
		return "undefined"
	case NullType:
		return "null"
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		return NumberToString(x)
	case string:
		return x
	case goArray:
		return arrayJoinDyn(x, ",")
	case interface{ JSString() string }:
		return x.JSString()
	}
	return "[object Object]"
}

// StrEq reports whether dynamic value v strictly equals s (===),
// unwrapping boxed rt.Opt[string] values on the slow path.
func StrEq(v Value, s string) bool {
	if x, ok := v.(string); ok {
		return x == s
	}
	return strEqSlow(v, s)
}

//go:noinline
func strEqSlow(v Value, s string) bool {
	switch x := v.(type) {
	case nil, UndefinedType, NullType, float64, bool, *Object:
		return false
	case Opt[string]:
		return x.Ok && x.V == s
	case Opt[float64], Opt[bool]:
		return false
	}
	if o, ok := v.(optValuer); ok {
		return StrEq(o.OptValue(), s)
	}
	return false
}

// BoolEq reports whether dynamic value v strictly equals b (===),
// unwrapping boxed rt.Opt[bool] values on the slow path.
func BoolEq(v Value, b bool) bool {
	if x, ok := v.(bool); ok {
		return x == b
	}
	return boolEqSlow(v, b)
}

//go:noinline
func boolEqSlow(v Value, b bool) bool {
	switch x := v.(type) {
	case nil, UndefinedType, NullType, float64, string, *Object:
		return false
	case Opt[bool]:
		return x.Ok && x.V == b
	case Opt[float64], Opt[string]:
		return false
	}
	if o, ok := v.(optValuer); ok {
		return BoolEq(o.OptValue(), b)
	}
	return false
}

// StrictEquals is ===.
func StrictEquals(a, b Value) bool {
	switch x := a.(type) {
	case float64:
		if y, ok := b.(float64); ok {
			return x == y
		}
		if o, ok := b.(Opt[float64]); ok {
			return o.Ok && x == o.V
		}
		if o, ok := b.(optValuer); ok {
			return StrictEquals(a, o.OptValue())
		}
		return false
	case string:
		return StrEq(b, x)
	case bool:
		return BoolEq(b, x)
	case nil, UndefinedType:
		return isUndefined(b)
	case NullType:
		if _, ok := b.(NullType); ok {
			return true
		}
		if o, ok := b.(optValuer); ok {
			_, ok := unwrapOpt(o.OptValue()).(NullType)
			return ok
		}
		return false
	case *Object:
		if x == nil {
			return isUndefined(b)
		}
		if y, ok := b.(*Object); ok {
			return x == y
		}
	case Opt[float64]:
		if !x.Ok {
			return isUndefined(b)
		}
		if y, ok := b.(float64); ok {
			return x.V == y
		}
		if y, ok := b.(Opt[float64]); ok {
			return y.Ok && x.V == y.V
		}
		if o, ok := b.(optValuer); ok {
			return StrictEquals(x.V, o.OptValue())
		}
		return false
	case Opt[string]:
		if !x.Ok {
			return isUndefined(b)
		}
		return StrEq(b, x.V)
	case Opt[bool]:
		if !x.Ok {
			return isUndefined(b)
		}
		return BoolEq(b, x.V)
	}
	return strictEqualsSlow(a, b)
}

func strictEqualsSlow(a, b Value) bool {
	ha := *(*ifaceHeader)(unsafe.Pointer(&a))
	hb := *(*ifaceHeader)(unsafe.Pointer(&b))
	if ha.tab == hb.tab {
		if ha.data == nil {
			return hb.data == nil
		}
		if ha.data == hb.data {
			if _, ok := a.(optValuer); !ok {
				return true
			}
		} else if _, ok := a.(Ordered); ok {
			return false
		}
	}
	a, b = unwrapOpt(a), unwrapOpt(b)
	switch x := a.(type) {
	case float64:
		y, ok := b.(float64)
		return ok && x == y
	case nil, UndefinedType:
		return isUndefined(b)
	case *BigInt:
		// A bigint is a primitive: equal values are ===.
		y, ok := b.(*BigInt)
		return ok && x != nil && y != nil && x.V.Cmp(y.V) == 0
	}
	if isUndefined(a) {
		return isUndefined(b)
	}
	if isFuncValue(a) || isFuncValue(b) {
		// A callable object converted to a Go func is that object.
		a, b = FuncOrigin(a), FuncOrigin(b)
		if isFuncValue(a) {
			return isFuncValue(b) && funcIdentity(a) == funcIdentity(b)
		}
		return a == b
	}
	if a == b {
		return true
	}
	// Copies of one array made by conversions (array views).
	if _, ok := a.(goArray); ok {
		if _, ok := b.(goArray); ok {
			return SameArray(a, b)
		}
	}
	// Views of one Map or Set as other instantiations (viewCollection).
	if ma, ok := a.(mapCoreProvider); ok {
		if mb, ok := b.(mapCoreProvider); ok {
			return !isNilPointer(a) && !isNilPointer(b) && ma.mapCore() == mb.mapCore()
		}
	}
	if sa, ok := a.(setCoreProvider); ok {
		if sb, ok := b.(setCoreProvider); ok {
			return !isNilPointer(a) && !isNilPointer(b) && sa.setCore() == sb.setCore()
		}
	}
	// A record viewing or copied from an object is that object.
	ia, ib := ObjectIdentity(a), ObjectIdentity(b)
	if ia == nil {
		ia = a
	}
	if ib == nil {
		ib = b
	}
	if ia == ib {
		return true
	}
	// One data struct seen as two types of the same layout (a pointer
	// conversion keeps the object): the same X_keys field is the same object.
	if ka, ok := ia.(interface{ XKeys() (**Keys, *FieldOrder) }); ok && !isNilPointer(ia) && !isNilPointer(ib) {
		if kb, ok := ib.(interface{ XKeys() (**Keys, *FieldOrder) }); ok {
			pa, _ := ka.XKeys()
			pb, _ := kb.XKeys()
			return pa == pb && pa != nil
		}
	}
	return false
}

// LooseEquals is == for the values this runtime holds.
func LooseEquals(a, b Value) bool {
	a, b = unwrapOpt(a), unwrapOpt(b)
	if IsNullish(a) || IsNullish(b) {
		return IsNullish(a) && IsNullish(b)
	}
	switch a.(type) {
	case float64, string, bool:
		switch b.(type) {
		case float64, string, bool:
			if sa, ok := a.(string); ok {
				if sb, ok := b.(string); ok {
					return sa == sb
				}
			}
			return ToNumber(a) == ToNumber(b)
		}
	}
	return StrictEquals(a, b)
}

func isUndefined(v Value) bool {
	if (*ifaceHeader)(unsafe.Pointer(&v)).data == nil {
		return true
	}
	switch x := v.(type) {
	case UndefinedType:
		return true
	case NullType, string, float64, bool, *Object:
		return false
	case Opt[string]:
		return !x.Ok
	case Opt[float64]:
		return !x.Ok
	case Opt[bool]:
		return !x.Ok
	case Ordered, goArray, mapCoreProvider, setCoreProvider:
		return false
	case optValuer:
		return isUndefined(x.OptValue())
	}
	return isNilPointer(v)
}

// Add is the + operator on dynamic values.
func Add(a, b Value) Value {
	_, sa := a.(string)
	_, sb := b.(string)
	if sa || sb {
		return StrCat(ToString(a), ToString(b))
	}
	return ToNumber(a) + ToNumber(b)
}

// StringToNumber is ToNumber applied to a string.
func StringToNumber(s string) float64 {
	t := strings.TrimSpace(s)
	if t == "" {
		return 0
	}
	return parseNumberLiteral(t)
}

// IsUndefined reports whether v is undefined, which a default value replaces.
func IsUndefined(v Value) bool { return isUndefined(v) }

// NilAsNull is v, or null when v is a nil pointer (a T | null value).
func NilAsNull(v Value) Value {
	if v == nil || isNilPointer(v) {
		return Null
	}
	return v
}

// OnceValue is *slot, set by mk on first use (a namespace's one object).
func OnceValue(slot *Value, mk func() Value) Value {
	if *slot == nil {
		*slot = mk()
	}
	return *slot
}

// OrUndefined is v, or undefined for a nil v (a value stored where nil means
// absent and undefined means present).
func OrUndefined(v Value) Value {
	if v == nil {
		return Undefined
	}
	return v
}

const (
	smallNumMax     = 1024
	boxNumPageShift = 7
	boxNumPageSize  = 1 << boxNumPageShift // 128
	boxNumNumPages  = 512                  // 512 * 128 = 65536 (0..65535)
	boxNumMaxCached = boxNumNumPages * boxNumPageSize
)

type boxNumPage struct {
	vals [boxNumPageSize]Value
	nums [boxNumPageSize]float64
}

var (
	float64EfaceTyp = func() unsafe.Pointer {
		var v Value = float64(0)
		return (*eface)(unsafe.Pointer(&v)).typ
	}()
	smallNumsBuf [smallNumMax + 1]float64
	smallNums    [smallNumMax + 1]Value
	negOneBuf    = float64(-1)
	negOneVal    Value
	pow2NumsBuf  [31]float64
	pow2NumVals  [31]Value
	boxNumPages  [boxNumNumPages]atomic.Pointer[boxNumPage]
)

func makeFloat64Value(p *float64) Value {
	var v Value
	e := (*eface)(unsafe.Pointer(&v))
	e.typ = float64EfaceTyp
	e.data = unsafe.Pointer(p)
	return v
}

func init() {
	negOneVal = makeFloat64Value(&negOneBuf)
	for i := 0; i <= smallNumMax; i++ {
		smallNumsBuf[i] = float64(i)
		smallNums[i] = makeFloat64Value(&smallNumsBuf[i])
	}
	for b := 0; b < len(pow2NumVals); b++ {
		pow2NumsBuf[b] = float64(int(1) << uint(b))
		pow2NumVals[b] = makeFloat64Value(&pow2NumsBuf[b])
	}
}

//go:noinline
func initBoxNumPage(page int) *boxNumPage {
	p := new(boxNumPage)
	base := page << boxNumPageShift
	for i := range p.nums {
		p.nums[i] = float64(base + i)
		p.vals[i] = makeFloat64Value(&p.nums[i])
	}
	if boxNumPages[page].CompareAndSwap(nil, p) {
		return p
	}
	return boxNumPages[page].Load()
}

// BoxNum boxes a float64 into a dynamic Value, reusing pre-boxed values for
// common integers (-1..65535, excluding -0.0, and single-bit flags up to 1<<30)
// to avoid heap allocations.
func BoxNum(x float64) Value {
	i := int(x)
	if uint(i) <= smallNumMax && float64(i) == x && (i != 0 || !math.Signbit(x)) {
		return smallNums[i]
	}
	return boxNumSlow(x)
}

//go:noinline
func boxNumSlow(x float64) Value {
	i := int(x)
	if float64(i) == x {
		if i == -1 {
			return negOneVal
		}
		if uint(i) < boxNumMaxCached && (i != 0 || !math.Signbit(x)) {
			page := i >> boxNumPageShift
			p := boxNumPages[page].Load()
			if p == nil {
				p = initBoxNumPage(page)
			}
			return p.vals[i&(boxNumPageSize-1)]
		}
		if i > 0 && i&(i-1) == 0 && i <= 1<<30 {
			return pow2NumVals[bits.TrailingZeros(uint(i))]
		}
	}
	return x
}
