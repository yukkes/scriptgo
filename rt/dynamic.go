package rt

import (
	"iter"
	"math"
	"reflect"
	"strings"
	"sync"
)

// All iterates a Map's entries in insertion order, as for-of over a Map does.
func (m *OrderedMap[K, V]) All() iter.Seq2[K, V] {
	return func(yield func(K, V) bool) {
		m.Entries(yield)
	}
}

// SymbolIterator is the well-known Symbol.iterator value.
var SymbolIterator = SymbolFor("Symbol.iterator")

// As unboxes a dynamic Value to a nilable Go type T, returning the zero value
// (nil) when v is nil, Undefined, or Null.
func As[T any](v Value) T {
	if v == nil || v == Undefined || v == Null {
		var zero T
		return zero
	}
	if t, ok := v.(T); ok {
		return t
	}
	// A forwarding Proxy stands for the object its get trap reads from.
	if p, ok := v.(*Proxy); ok {
		if t, ok := p.Resolve().(T); ok {
			return t
		}
	}
	// `{} as T` for a class or struct pointer: no such object exists yet.
	if o, ok := v.(*Object); ok && len(o.props) == 0 {
		if reflect.TypeOf((*T)(nil)).Elem().Kind() == reflect.Pointer {
			var zero T
			return zero
		}
	}
	// A function held with another Go signature than the one expected here
	// (generic instantiations, erased callbacks): adapt it.
	if t := reflect.TypeOf((*T)(nil)).Elem(); t.Kind() == reflect.Func && reflect.TypeOf(v).Kind() == reflect.Func {
		return adaptFuncValue(reflect.ValueOf(v), t).Interface().(T)
	}
	// Another generated object shape with the same properties, or a promise
	// of another element type.
	if out, ok := convertShape(v, reflect.TypeOf((*T)(nil)).Elem()); ok {
		return out.Interface().(T)
	}
	if out, ok := convertPromise(v, reflect.TypeOf((*T)(nil)).Elem()); ok {
		return out.Interface().(T)
	}
	// An async iterable object where an AsyncGenerator is expected.
	if t := reflect.TypeOf((*T)(nil)).Elem(); t.Kind() == reflect.Pointer {
		if it := asAnyAsyncIter(v); it != nil {
			nv := reflect.New(t.Elem())
			if ad, ok := nv.Interface().(asyncAdopter); ok {
				ad.adoptAsyncIterable(it)
				return nv.Interface().(T)
			}
		}
	}
	return v.(T)
}

// AsArray unboxes a dynamic Value into *Array[T]. If v is already *Array[T],
// it returns v directly without copying; if v is another *Array[U], it maps
// each element with conv.
func AsArray[T any](v Value, conv func(Value) T) *Array[T] {
	if IsNullish(v) {
		return nil
	}
	if a, ok := v.(*Array[T]); ok {
		return a
	}
	if a, ok := v.(arrayLike); ok {
		vals := a.inspectValues()
		out := make([]T, len(vals))
		for i, x := range vals {
			out[i] = conv(x)
		}
		return &Array[T]{Items: out}
	}
	return v.(*Array[T])
}

// Keys iterates a Map's keys.
func (m *OrderedMap[K, V]) Keys() iter.Seq[K] {
	return func(yield func(K) bool) {
		m.Entries(func(k K, _ V) bool { return yield(k) })
	}
}

// Values iterates a Map's values.
func (m *OrderedMap[K, V]) Values() iter.Seq[V] {
	return func(yield func(V) bool) {
		m.Entries(func(_ K, v V) bool { return yield(v) })
	}
}

// Fields is implemented by generated class structs so dynamic code can read
// and write their fields by name.
type Fields interface {
	GetField(name string) (Value, bool)
	SetField(name string, v Value) bool
}

// Methods is implemented by generated class structs that enter rt.Value so
// dynamic method calls (e.g. via TS interfaces with optional methods) dispatch
// via a compile-time switch without reflect.MethodByName.
type Methods interface {
	CallMethod(name string, args ...Value) (Value, bool)
	HasMethod(name string) bool
}

// indexedValue is implemented by *Array[T] and *Record[V] for dynamic indexing.
type indexedValue interface {
	getIndexDyn(k Value) Value
	setIndexDyn(k Value, val Value)
}

// iterLike is implemented by iterables (*Array[T], *OrderedSet[T], *Segments, *Iter[T]).
type iterLike interface {
	iterValuesDyn() []Value
}

// GetIndex reads v[k] on a dynamic value.
func GetIndex(v Value, k Value) Value {
	if IsNullish(v) {
		Throw(NewTypeError("Cannot read properties of " + ToString(v)))
	}
	if ma, ok := v.(*MatchArray); ok {
		if f, ok := k.(float64); ok {
			n := int(f)
			if float64(n) == f && n >= 0 && n < len(ma.Items) {
				return ma.Items[n]
			}
			return Undefined
		}
	}
	if x, ok := v.(indexedValue); ok {
		return x.getIndexDyn(k)
	}
	if s, ok := v.(string); ok {
		if n, ok := k.(float64); ok {
			if n >= 0 && n < StrLen(s) {
				return StrCharAt(s, n)
			}
			return Undefined
		}
	}
	if b, ok := v.(*Bytes); ok {
		if n, ok := k.(float64); ok {
			return b.At(n)
		}
	}
	if m, ok := v.(Methods); ok && m.HasMethod(ToString(k)) {
		name := ToString(k)
		return func(args ...Value) Value {
			res, _ := m.CallMethod(name, args...)
			return res
		}
	}
	return GetProp(v, ToString(k))
}

// SetIndex writes v[k] = val on a dynamic value.
func SetIndex(v Value, k Value, val Value) {
	if IsNullish(v) {
		Throw(NewTypeError("Cannot set properties of " + ToString(v)))
	}
	if x, ok := v.(indexedValue); ok {
		x.setIndexDyn(k, val)
		return
	}
	if b, ok := v.(*Bytes); ok {
		if n, ok := k.(float64); ok {
			b.Set(n, ToNumber(val))
			return
		}
	}
	SetProp(v, ToString(k), val)
}

// HasMethod reports whether v has a callable method named name.
func HasMethod(v Value, name string) bool {
	if IsNullish(v) {
		return false
	}
	if m, ok := v.(Methods); ok && m.HasMethod(name) {
		return true
	}
	if f := GetProp(v, name); !IsNullish(f) {
		return true
	}
	return false
}

// CallMethod invokes v[name](args...) on a dynamic value without reflect.MethodByName.
func CallMethod(v Value, name string, args ...Value) Value {
	if IsNullish(v) {
		Throw(NewTypeError("Cannot read properties of " + ToString(v) + " (reading '" + name + "')"))
	}
	if m, ok := v.(Methods); ok {
		if res, found := m.CallMethod(name, args...); found {
			return res
		}
	}
	switch x := v.(type) {
	case string:
		switch name {
		case "toLowerCase":
			return strings.ToLower(x)
		case "toUpperCase":
			return strings.ToUpper(x)
		case "trim":
			return StrTrim(x)
		case "trimStart":
			return StrTrimStart(x)
		case "trimEnd":
			return StrTrimEnd(x)
		case "includes":
			if len(args) > 0 {
				return strings.Contains(x, ToString(args[0]))
			}
		case "startsWith":
			if len(args) > 0 {
				return strings.HasPrefix(x, ToString(args[0]))
			}
		case "endsWith":
			if len(args) > 0 {
				return strings.HasSuffix(x, ToString(args[0]))
			}
		case "slice":
			if len(args) >= 2 {
				return StrSlice(x, ToNumber(args[0]), ToNumber(args[1]))
			}
			if len(args) == 1 {
				return StrSlice(x, ToNumber(args[0]))
			}
			return x
		case "replace":
			if len(args) >= 2 {
				if re, ok := args[0].(*RegExp); ok {
					return StrReplaceRe(x, re, ToString(args[1]))
				}
				return strings.Replace(x, ToString(args[0]), ToString(args[1]), 1)
			}
		case "split":
			if len(args) >= 1 {
				if re, ok := args[0].(*RegExp); ok {
					return StrSplitRe(x, re)
				}
				return StrSplit(x, ToString(args[0]))
			}
		case "toString":
			return x
		}
	case *Bytes:
		switch name {
		case "toString":
			if len(args) > 0 {
				return x.ToString(ToString(args[0]))
			}
			return x.ToString()
		}
	case interface{ Has(string) bool }:
		if name == "has" && len(args) > 0 {
			return x.Has(ToString(args[0]))
		}
	case interface{ Next() Value }:
		if name == "next" {
			return x.Next()
		}
	}
	if name == "toString" {
		return ToString(v)
	}
	if isFuncValue(v) {
		switch name {
		case "bind":
			// this is not modelled for plain Go funcs; only bound arguments apply.
			bound := []Value(nil)
			if len(args) > 1 {
				bound = append(bound, args[1:]...)
			}
			if len(bound) == 0 {
				return v
			}
			return func(rest ...Value) Value {
				return CallDynamic(v, append(append([]Value(nil), bound...), rest...)...)
			}
		case "call":
			if len(args) > 0 {
				args = args[1:]
			}
			return CallDynamic(v, args...)
		case "apply":
			var list []Value
			if len(args) > 1 && !IsNullish(args[1]) {
				if al, ok := args[1].(arrayLike); ok {
					list = al.inspectValues()
				}
			}
			return CallDynamic(v, list...)
		}
	}
	if fn := GetProp(v, name); !IsNullish(fn) {
		return CallDynamic(fn, args...)
	}
	Throw(NewTypeError(ToString(v) + "." + name + " is not a function"))
	return Undefined
}

// CallDynamic invokes a dynamic function value.
func CallDynamic(fn Value, args ...Value) Value {
	switch f := fn.(type) {
	case func(...Value) Value:
		return f(args...)
	case func(...Value):
		f(args...)
		return Undefined
	case func() Value:
		return f()
	case func():
		f()
		return Undefined
	case func(Value) Value:
		var a Value = Undefined
		if len(args) > 0 {
			a = args[0]
		}
		return f(a)
	case func(Value):
		var a Value = Undefined
		if len(args) > 0 {
			a = args[0]
		}
		f(a)
		return Undefined
	case func(Value, Value) Value:
		var a, b Value = Undefined, Undefined
		if len(args) > 0 {
			a = args[0]
		}
		if len(args) > 1 {
			b = args[1]
		}
		return f(a, b)
	case func(Value, Value):
		var a, b Value = Undefined, Undefined
		if len(args) > 0 {
			a = args[0]
		}
		if len(args) > 1 {
			b = args[1]
		}
		f(a, b)
		return Undefined
	case func(string) Value:
		var a string
		if len(args) > 0 {
			a = ToString(args[0])
		}
		return f(a)
	case func(string) string:
		var a string
		if len(args) > 0 {
			a = ToString(args[0])
		}
		return f(a)
	case func(string) bool:
		var a string
		if len(args) > 0 {
			a = ToString(args[0])
		}
		return f(a)
	case func(float64) Value:
		var a float64
		if len(args) > 0 {
			a = ToNumber(args[0])
		}
		return f(a)
	}
	if c, ok := fn.(interface{ CallValue(...Value) Value }); ok {
		return c.CallValue(args...)
	}
	if res, ok := reflectCall(fn, args); ok {
		return res
	}
	Throw(NewTypeError("value is not a function"))
	return Undefined
}

// IterValues collects elements of any JS iterable into a []Value slice.
func IterValues(v Value) []Value {
	if IsNullish(v) {
		return nil
	}
	if it, ok := v.(iterLike); ok {
		return it.iterValuesDyn()
	}
	switch x := v.(type) {
	case string:
		chars := StrChars(x)
		out := make([]Value, len(chars))
		for i, c := range chars {
			out[i] = c
		}
		return out
	case *Segments:
		out := make([]Value, len(x.Items))
		for i, s := range x.Items {
			out[i] = s
		}
		return out
	case *Bytes:
		out := make([]Value, len(x.Data))
		for i, b := range x.Data {
			out[i] = float64(b)
		}
		return out
	}
	return nil
}

// GetProp reads v[name] on a dynamic value.
// SelfKey is a property name no script uses: reading it returns the object
// itself, which lets a forwarding Proxy's get trap reveal its target.
const SelfKey = "\x00scriptgo:self"

func GetProp(v Value, name string) Value {
	if name == SelfKey && !IsNullish(v) {
		return v
	}
	switch x := v.(type) {
	case *Object:
		return x.Get(name)
	case *MatchArray:
		switch name {
		case "index":
			return x.Index
		case "input":
			return x.Input
		case "groups":
			return x.Groups
		case "length":
			return float64(len(x.Items))
		}
	case *RegExp:
		switch name {
		case "source":
			return x.Source
		case "flags":
			return x.Flags
		case "lastIndex":
			return x.LastIndex
		}
	case *Error:
		// name, message, stack, cause, code and any own property.
		if x != nil {
			if f, ok := x.GetField(name); ok {
				return f
			}
		}
	case string:
		if name == "length" {
			return StrLen(x)
		}
	case arrayLike:
		if name == "length" {
			return float64(len(x.inspectValues()))
		}
	case Fields:
		if f, ok := x.GetField(name); ok {
			return f
		}
	}
	if m, ok := v.(Methods); ok && m.HasMethod(name) {
		return func(args ...Value) Value {
			res, _ := m.CallMethod(name, args...)
			return res
		}
	}
	if IsNullish(v) {
		Throw(NewTypeError("Cannot read properties of " + ToString(v) + " (reading '" + name + "')"))
	}
	return Undefined
}

// SetProp writes v[name] = value on a dynamic value.
func SetProp(v Value, name string, value Value) {
	switch x := v.(type) {
	case *Object:
		x.Put(name, value)
		return
	case Fields:
		if x.SetField(name, value) {
			return
		}
	}
	if IsNullish(v) {
		Throw(NewTypeError("Cannot set properties of " + ToString(v) + " (setting '" + name + "')"))
	}
}

// HasProp is the in operator on a dynamic value.
func HasProp(v Value, name string) bool {
	if m, ok := v.(Methods); ok && m.HasMethod(name) {
		return true
	}
	switch x := v.(type) {
	case *Object:
		return x.Has(name)
	case interface{ Has(string) bool }:
		return x.Has(name)
	case Fields:
		_, ok := x.GetField(name)
		return ok
	}
	if IsNullish(v) {
		Throw(NewTypeError("Cannot use 'in' operator to search for '" + name + "' in " + ToString(v)))
	}
	return false
}

// DeleteProp is the delete operator on a dynamic value.
func DeleteProp(v Value, name string) bool {
	switch x := v.(type) {
	case *Object:
		return x.Delete(name)
	case interface{ Delete(string) bool }:
		return x.Delete(name)
	}
	if IsNullish(v) {
		Throw(NewTypeError("Cannot convert undefined or null to object"))
	}
	return true
}

// NewTypeError is new TypeError(message).
func NewTypeError(message string, opts ...Value) *Error {
	e := NewError(message, opts...)
	e.Name = "TypeError"
	return e
}

// MathMax is Math.max.
func MathMax(xs ...float64) float64 {
	r := math.Inf(-1)
	for _, x := range xs {
		if math.IsNaN(x) {
			return x
		}
		if x > r || (x == 0 && r == 0 && !math.Signbit(x)) {
			r = x
		}
	}
	return r
}

// MathMin is Math.min.
func MathMin(xs ...float64) float64 {
	r := math.Inf(1)
	for _, x := range xs {
		if math.IsNaN(x) {
			return x
		}
		if x < r || (x == 0 && r == 0 && math.Signbit(x)) {
			r = x
		}
	}
	return r
}

// MathRound is Math.round: halves round toward +Infinity.
func MathRound(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	return math.Floor(x + 0.5)
}

// ObjectKeys is Object.keys for dynamic values.
func ObjectKeys(v Value) *Array[string] {
	switch x := v.(type) {
	case *Object:
		return x.Keys()
	case interface{ inspectRecord() ([]string, []Value) }:
		ks, _ := x.inspectRecord()
		return NewArray(ks...)
	case Inspectable:
		_, ks, _ := x.InspectFields()
		return NewArray(ks...)
	}
	return NewArray[string]()
}

// ObjectValues is Object.values for dynamic values.
func ObjectValues(v Value) *Array[Value] {
	switch x := v.(type) {
	case *Object:
		out := make([]Value, len(x.keys))
		for i, k := range x.keys {
			out[i] = x.props[k]
		}
		return &Array[Value]{Items: out}
	case interface{ inspectRecord() ([]string, []Value) }:
		_, vs := x.inspectRecord()
		return &Array[Value]{Items: vs}
	case Inspectable:
		_, _, vs := x.InspectFields()
		return &Array[Value]{Items: vs}
	}
	return NewArray[Value]()
}

// ObjectEntries is Object.entries for dynamic values.
func ObjectEntries(v Value) *Array[*Array[Value]] {
	switch x := v.(type) {
	case *Object:
		out := make([]*Array[Value], len(x.keys))
		for i, k := range x.keys {
			out[i] = NewArray[Value](k, x.props[k])
		}
		return &Array[*Array[Value]]{Items: out}
	case interface{ inspectRecord() ([]string, []Value) }:
		ks, vs := x.inspectRecord()
		out := make([]*Array[Value], len(ks))
		for i, k := range ks {
			out[i] = NewArray[Value](k, vs[i])
		}
		return &Array[*Array[Value]]{Items: out}
	case Inspectable:
		_, ks, vs := x.InspectFields()
		out := make([]*Array[Value], len(ks))
		for i, k := range ks {
			out[i] = NewArray[Value](k, vs[i])
		}
		return &Array[*Array[Value]]{Items: out}
	}
	return NewArray[*Array[Value]]()
}

// ObjectAssign is Object.assign for dynamic objects.
func ObjectAssign(target Value, sources ...Value) Value {
	for _, src := range sources {
		if IsNullish(src) {
			continue
		}
		switch s := src.(type) {
		case *Object:
			for _, k := range s.keys {
				SetProp(target, k, s.props[k])
			}
		case interface{ inspectRecord() ([]string, []Value) }:
			ks, vs := s.inspectRecord()
			for i, k := range ks {
				SetProp(target, k, vs[i])
			}
		case Inspectable:
			_, ks, vs := s.InspectFields()
			for i, k := range ks {
				SetProp(target, k, vs[i])
			}
		}
	}
	return target
}

// Symbol is a JavaScript Symbol value compared by pointer identity.
type Symbol struct {
	Description string
}

// JSString is Symbol.prototype.toString.
func (s *Symbol) JSString() string {
	return "Symbol(" + s.Description + ")"
}

// NewSymbol is Symbol(description).
func NewSymbol(desc ...string) *Symbol {
	d := ""
	if len(desc) > 0 {
		d = desc[0]
	}
	return &Symbol{Description: d}
}

var symbolRegistry sync.Map // string -> *Symbol

// SymbolFor is Symbol.for(key).
func SymbolFor(key string) *Symbol {
	if v, ok := symbolRegistry.Load(key); ok {
		return v.(*Symbol)
	}
	sym, _ := symbolRegistry.LoadOrStore(key, &Symbol{Description: key})
	return sym.(*Symbol)
}

// StructuredClone deep-clones JSON-like values, arrays, objects, Maps, Sets, and RegExps.
func StructuredClone[T any](v T) T {
	return cloneValue(any(v)).(T)
}

func cloneValue(v Value) Value {
	switch x := v.(type) {
	case nil, UndefinedType, NullType, bool, float64, string, *Symbol:
		return v
	case *RegExp:
		return NewRegExp(x.Source, x.Flags)
	case *Object:
		o := NewObject()
		for _, k := range x.keys {
			o.Put(k, cloneValue(x.props[k]))
		}
		return o
	case *Array[Value]:
		out := make([]Value, len(x.Items))
		for i, it := range x.Items {
			out[i] = cloneValue(it)
		}
		return &Array[Value]{Items: out}
	case *Array[float64]:
		return &Array[float64]{Items: append([]float64(nil), x.Items...)}
	case *Array[string]:
		return &Array[string]{Items: append([]string(nil), x.Items...)}
	case *Array[bool]:
		return &Array[bool]{Items: append([]bool(nil), x.Items...)}
	case *Record[Value]:
		ks, vs := x.inspectRecord()
		out := make([]Value, len(vs))
		for i, it := range vs {
			out[i] = cloneValue(it)
		}
		return NewRecord(ks, out)
	case *Record[float64]:
		return NewRecord(x.Keys().Items, x.Values().Items)
	case *Record[string]:
		return NewRecord(x.Keys().Items, x.Values().Items)
	case *Record[bool]:
		return NewRecord(x.Keys().Items, x.Values().Items)
	}
	return v
}
