package rt

// Opt holds an optional primitive value (number | undefined, string | undefined,
// boolean | undefined) without heap allocation or boxing. The zero value
// represents undefined (Ok == false).
type Opt[T any] struct {
	V  T
	Ok bool
}

// Some wraps a present value in an Opt.
func Some[T any](v T) Opt[T] { return Opt[T]{V: v, Ok: true} }

// None is an absent Opt (undefined).
func None[T any]() Opt[T] { return Opt[T]{} }

// OptEq reports whether o is present and equal to v.
func OptEq[T comparable](o Opt[T], v T) bool { return o.Ok && o.V == v }

// OptNe reports whether o is absent or not equal to v.
func OptNe[T comparable](o Opt[T], v T) bool { return !o.Ok || o.V != v }

// OptTruthyBool reports whether an optional boolean is present and true.
func OptTruthyBool(o Opt[bool]) bool { return o.Ok && o.V }

// OptTruthyString reports whether an optional string is present and non-empty.
func OptTruthyString(o Opt[string]) bool { return o.Ok && o.V != "" }

// OptTruthyNumber reports whether an optional number is present, non-zero, and not NaN.
func OptTruthyNumber(o Opt[float64]) bool { return o.Ok && o.V != 0 && o.V == o.V }

// NumberTruthy reports whether a JS number is truthy (non-zero and not NaN).
func NumberTruthy(x float64) bool { return x != 0 && x == x }

// Or returns the value if present, otherwise fallback.
func (o Opt[T]) Or(fallback T) T {
	if o.Ok {
		return o.V
	}
	return fallback
}

// OrOpt returns o if present, otherwise fallback.
func (o Opt[T]) OrOpt(fallback Opt[T]) Opt[T] {
	if o.Ok {
		return o
	}
	return fallback
}

// If selects a when cond is true, otherwise b (used only when both branches are pure).
func If[T any](cond bool, a, b T) T {
	if cond {
		return a
	}
	return b
}

// PtrOr returns p when non-nil, otherwise fallback.
func PtrOr[T any](p, fallback *T) *T {
	if p != nil {
		return p
	}
	return fallback
}

// NullishOr returns v when non-nullish, otherwise fallback.
func NullishOr(v, fallback Value) Value {
	if !IsNullish(v) {
		return v
	}
	return fallback
}

// StrOr returns s when non-empty, otherwise fallback.
func StrOr(s, fallback string) string {
	if s != "" {
		return s
	}
	return fallback
}

// OptValue converts an Opt to a dynamic Value (V or Undefined).
func (o Opt[T]) OptValue() Value {
	if !o.Ok {
		return Undefined
	}
	if f, ok := any(o.V).(float64); ok {
		return BoxNum(f)
	}
	return o.V
}

// OptNumValue converts an Opt[float64] to a dynamic Value using BoxNum.
func OptNumValue(o Opt[float64]) Value {
	if !o.Ok {
		return Undefined
	}
	return BoxNum(o.V)
}

// ToValue aliases OptValue for convenient conversion to dynamic Value.
func (o Opt[T]) ToValue() Value { return o.OptValue() }

// OptFrom extracts an Opt[T] from a dynamic Value.
func OptFrom[T any](v Value) Opt[T] {
	if IsNullish(v) {
		return Opt[T]{}
	}
	if x, ok := v.(T); ok {
		return Opt[T]{V: x, Ok: true}
	}
	var zero T
	switch any(zero).(type) {
	case float64:
		return Opt[T]{V: any(ToNumber(v)).(T), Ok: true}
	case string:
		return Opt[T]{V: any(ToString(v)).(T), Ok: true}
	case bool:
		return Opt[T]{V: any(Truthy(v)).(T), Ok: true}
	}
	return Opt[T]{}
}

type optValuer interface{ OptValue() Value }

// SpreadObject builds a new dynamic *Object by copying own properties from
// each source (an *Object, *Record, Inspectable struct, or key-value pair
// slice passed via ObjectProps) in order.
func SpreadObject(parts ...Value) *Object {
	out := NewObject()
	for _, p := range parts {
		if IsNullish(p) {
			continue
		}
		switch s := p.(type) {
		case *Object:
			for _, k := range s.keys {
				out.Put(k, s.Get(k))
			}
			if s.syms != nil {
				for _, sp := range *s.syms {
					out.SymSet(sp.sym, sp.v)
				}
			}
		case interface{ inspectRecord() ([]string, []Value) }:
			ks, vs := s.inspectRecord()
			for i, k := range ks {
				out.Put(k, vs[i])
			}
		case Inspectable:
			_, ks, vs := s.InspectFields()
			for i, k := range ks {
				out.Put(k, vs[i])
			}
		case Ordered:
			_, ks, vs := structInspect(s)
			for i, k := range ks {
				out.Put(k, vs[i])
			}
		}
	}
	return out
}

// SpreadRecord builds a new *Record[V] by merging records and key-value maps in order.
func SpreadRecord[V any](parts ...*Record[V]) *Record[V] {
	out := NewRecord[V](nil, nil)
	for _, p := range parts {
		if p == nil {
			continue
		}
		for _, k := range p.keys() {
			out.Set(k, p.get(k))
		}
	}
	return out
}

// OmitObject returns a new *Object containing all own properties of src except omit.
func OmitObject(src Value, omit ...string) *Object {
	skip := map[string]bool{}
	for _, k := range omit {
		skip[k] = true
	}
	out := NewObject()
	switch s := src.(type) {
	case *Object:
		for _, k := range s.keys {
			if !skip[k] {
				out.Put(k, s.Get(k))
			}
		}
	case interface{ inspectRecord() ([]string, []Value) }:
		ks, vs := s.inspectRecord()
		for i, k := range ks {
			if !skip[k] {
				out.Put(k, vs[i])
			}
		}
	case Inspectable:
		_, ks, vs := s.InspectFields()
		for i, k := range ks {
			if !skip[k] {
				out.Put(k, vs[i])
			}
		}
	case Ordered:
		_, ks, vs := structInspect(s)
		for i, k := range ks {
			if !skip[k] {
				out.Put(k, vs[i])
			}
		}
	}
	return out
}

// OmitRecord returns a new *Record[V] containing all keys of src except omit.
func OmitRecord[V any](src *Record[V], omit ...string) *Record[V] {
	skip := map[string]bool{}
	for _, k := range omit {
		skip[k] = true
	}
	out := NewRecord[V](nil, nil)
	if src != nil {
		for _, k := range src.keys() {
			if !skip[k] {
				out.Set(k, src.get(k))
			}
		}
	}
	return out
}
