package rt

import (
	"iter"
	"math"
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
