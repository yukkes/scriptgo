package rt

import (
	"sort"
	"strconv"
)

// Record is a plain object used as a dictionary: a TypeScript type made only
// of a string index signature, such as Record<string, V>. Its keys follow
// JavaScript's property order: integer keys ascending, then the other keys in
// insertion order.
type Record[V any] struct {
	m *OrderedMap[string, V]
}

// NewRecord builds a record from an object literal's keys and values.
func NewRecord[V any](keys []string, values []V) *Record[V] {
	r := &Record[V]{m: NewMap[string, V]()}
	for i, k := range keys {
		r.m.Set(k, values[i])
	}
	return r
}

// Get reads r[k]; a missing key yields the zero value of V.
func (r *Record[V]) Get(k string) V { return r.m.Get(k) }

// Elem reads r[k] where the program tests the result for undefined.
func (r *Record[V]) Elem(k string) Value {
	if !r.m.Has(k) {
		return Undefined
	}
	v := any(r.m.Get(k))
	if o, ok := v.(optValuer); ok {
		return o.OptValue()
	}
	return v
}

// Has is the in operator.
func (r *Record[V]) Has(k string) bool { return r.m.Has(k) }

// Set writes r[k] = v.
func (r *Record[V]) Set(k string, v V) { r.m.Set(k, v) }

// Delete is the delete operator.
func (r *Record[V]) Delete(k string) bool {
	r.m.Delete(k)
	return true
}

// GetField implements Fields so rt.GetProp reads entries from a typed Record.
func (r *Record[V]) GetField(name string) (Value, bool) {
	if r == nil || !r.m.Has(name) {
		return Undefined, false
	}
	v := any(r.m.Get(name))
	if o, ok := v.(optValuer); ok {
		return o.OptValue(), true
	}
	return v, true
}

// SetField implements Fields so rt.SetProp writes entries into a typed Record.
func (r *Record[V]) SetField(name string, v Value) bool {
	if r == nil {
		return false
	}
	if x, ok := v.(V); ok {
		r.m.Set(name, x)
		return true
	}
	return false
}

func arrayIndex(k string) (uint64, bool) {
	if k == "" || (len(k) > 1 && k[0] == '0') {
		return 0, false
	}
	n, err := strconv.ParseUint(k, 10, 32)
	return n, err == nil && n < 1<<32-1
}

// keys lists the keys in JavaScript's property order.
func (r *Record[V]) keys() []string {
	var ints, rest []string
	r.m.Entries(func(k string, _ V) bool {
		if _, ok := arrayIndex(k); ok {
			ints = append(ints, k)
		} else {
			rest = append(rest, k)
		}
		return true
	})
	sort.Slice(ints, func(i, j int) bool {
		a, _ := arrayIndex(ints[i])
		b, _ := arrayIndex(ints[j])
		return a < b
	})
	return append(ints, rest...)
}

// Keys is Object.keys.
func (r *Record[V]) Keys() *Array[string] { return NewArray(r.keys()...) }

// Values is Object.values.
func (r *Record[V]) Values() *Array[V] {
	keys := r.keys()
	out := make([]V, len(keys))
	for i, k := range keys {
		out[i] = r.m.Get(k)
	}
	return &Array[V]{Items: out}
}

// Entries is Object.entries.
func (r *Record[V]) Entries() *Array[*Array[Value]] {
	keys := r.keys()
	out := make([]*Array[Value], len(keys))
	for i, k := range keys {
		out[i] = NewArray[Value](k, r.m.Get(k))
	}
	return &Array[*Array[Value]]{Items: out}
}

func (r *Record[V]) inspectRecord() ([]string, []Value) {
	keys := r.keys()
	values := make([]Value, len(keys))
	for i, k := range keys {
		values[i] = r.m.Get(k)
	}
	return keys, values
}

// JSString is the object's String() form.
func (r *Record[V]) JSString() string { return "[object Object]" }

func (r *Record[V]) getIndexDyn(k Value) Value {
	return r.Elem(ToString(k))
}

func (r *Record[V]) setIndexDyn(k Value, val Value) {
	if v, ok := val.(V); ok {
		r.Set(ToString(k), v)
	}
}


// ConvertRecord copies a Record converting its values.
func ConvertRecord[V1, V2 any](r *Record[V1], vc func(V1) V2) *Record[V2] {
	if r == nil {
		return nil
	}
	ks := r.Keys().Items
	vs := make([]V2, len(ks))
	for i, k := range ks {
		vs[i] = vc(r.Get(k))
	}
	return NewRecord[V2](ks, vs)
}
