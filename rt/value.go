// Package rt is the runtime that generated Go code calls. Typed TypeScript
// values compile to plain Go values (float64, string, bool, struct pointers);
// a value whose type the generator does not trust is a Value, and every
// operation on it is one call into this package.
package rt

import (
	"math"
	"strings"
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
	v = unwrapOpt(v)
	switch v.(type) {
	case nil, UndefinedType, NullType:
		return true
	}
	return isNilPointer(v)
}

// Truthy is ToBoolean.
func Truthy(v Value) bool {
	v = unwrapOpt(v)
	switch x := v.(type) {
	case nil, UndefinedType, NullType:
		return false
	case bool:
		return x
	case float64:
		return x != 0 && !math.IsNaN(x)
	case string:
		return x != ""
	}
	return !isNilPointer(v)
}

// TypeOf is the typeof operator.
func TypeOf(v Value) string {
	v = unwrapOpt(v)
	switch v.(type) {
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
	v = unwrapOpt(v)
	switch x := v.(type) {
	case nil, UndefinedType:
		return math.NaN()
	case NullType:
		return 0
	case bool:
		if x {
			return 1
		}
		return 0
	case float64:
		return x
	case string:
		return StringToNumber(x)
	case *Date:
		return x.GetTime()
	}
	return math.NaN()
}

// ToString is the ToString abstract operation.
func ToString(v Value) string {
	v = unwrapOpt(v)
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
	case interface{ JSString() string }:
		return x.JSString()
	}
	return "[object Object]"
}

// StrictEquals is ===.
func StrictEquals(a, b Value) bool {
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
	if isFuncValue(a) {
		return isFuncValue(b) && funcIdentity(a) == funcIdentity(b)
	}
	if a == b {
		return true
	}
	// A record viewing or copied from an object is that object.
	ia, ib := ObjectIdentity(a), ObjectIdentity(b)
	if ia == nil {
		ia = a
	}
	if ib == nil {
		ib = b
	}
	return ia == ib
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
	v = unwrapOpt(v)
	switch v.(type) {
	case nil, UndefinedType:
		return true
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
