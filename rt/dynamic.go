package rt

import (
	"iter"
	"math"
	"sync"
)

// All iterates a Map's entries in insertion order, as for-of over a Map does.
func (m *OrderedMap[K, V]) All() iter.Seq2[K, V] {
	return func(yield func(K, V) bool) {
		m.Entries(yield)
	}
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

// GetProp reads v[name] on a dynamic value.
func GetProp(v Value, name string) Value {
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
		switch name {
		case "message":
			return x.Message
		case "name":
			return x.Name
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
func NewTypeError(message string) *Error {
	return &Error{Name: "TypeError", Message: message}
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
