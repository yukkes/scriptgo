package rt

import (
	"reflect"
	"unsafe"
)

type funcKey struct{ ptr uintptr }

type nanKey struct{}

// bigKey is a bigint's Map/Set key: its value.
type bigKey string

func mapKey(k any) any {
	if k == nil {
		return nil
	}
	switch x := k.(type) {
	case float64:
		// SameValueZero: NaN is one key, -0 is 0.
		if x != x {
			return nanKey{}
		}
		if x == 0 {
			return 0.0
		}
		return k
	case string, bool, int:
		return k
	case *Object, Ordered, goArray, mapCoreProvider, setCoreProvider, *Error, *RegExp, *Date:
		return k
	case *BigInt:
		if x != nil {
			return bigKey(x.V.String())
		}
	}
	if id := ObjectIdentity(k); id != nil {
		return id
	}
	rv := reflect.ValueOf(k)
	switch rv.Kind() {
	case reflect.Func:
		return funcKey{ptr: funcIdentity(k)}
	case reflect.Slice, reflect.Map:
		return funcKey{ptr: rv.Pointer()}
	}
	return k
}

// OrderedMap is a JavaScript Map: iteration follows insertion order.
type OrderedMap[K any, V any] struct {
	orderedMapCore
}

// NewMap builds an empty Map.
func NewMap[K any, V any]() *OrderedMap[K, V] {
	return &OrderedMap[K, V]{}
}

// Get is Map.prototype.get; a missing key yields the zero value.
func (m *OrderedMap[K, V]) Get(k K) V {
	if ks, ok := any(k).(string); ok {
		if i := m.findStr(ks); i >= 0 {
			if v, ok := m.entries[i].v.(V); ok {
				return v
			}
			return As[V](m.entries[i].v)
		}
		var zero V
		return zero
	}
	if raw, ok := m.orderedMapCore.getOK(k); ok {
		if v, ok := raw.(V); ok {
			return v
		}
		return As[V](raw)
	}
	var zero V
	return zero
}

// GetValue is Map.prototype.get returning Value, so missing keys yield undefined
// even when V is a primitive type such as float64 or string.
func (m *OrderedMap[K, V]) GetValue(k K) Value {
	if ks, ok := any(k).(string); ok {
		if i := m.findStr(ks); i >= 0 {
			return m.entries[i].v
		}
		return Undefined
	}
	return m.orderedMapCore.getValue(k)
}

// KeysArray returns a snapshot array of keys in insertion order.
func (m *OrderedMap[K, V]) KeysArray() *Array[K] {
	out := []K{}
	m.Entries(func(k K, _ V) bool { out = append(out, k); return true })
	return &Array[K]{Items: out}
}

// ValuesArray returns a snapshot array of values in insertion order.
func (m *OrderedMap[K, V]) ValuesArray() *Array[V] {
	out := []V{}
	m.Entries(func(_ K, v V) bool { out = append(out, v); return true })
	return &Array[V]{Items: out}
}

// Has is Map.prototype.has.
func (m *OrderedMap[K, V]) Has(k K) bool {
	if ks, ok := any(k).(string); ok {
		return m.findStr(ks) >= 0
	}
	return m.orderedMapCore.hasKey(k)
}

// Set is Map.prototype.set.
func (m *OrderedMap[K, V]) Set(k K, v V) *OrderedMap[K, V] {
	m.orderedMapCore.setKV(k, v)
	return m
}

// Delete is Map.prototype.delete.
func (m *OrderedMap[K, V]) Delete(k K) bool {
	return m.orderedMapCore.deleteKey(k)
}

// Entries visits the live entries in insertion order, including entries added
// during the visit, as a for-of over a Map does.
func (m *OrderedMap[K, V]) Entries(f func(K, V) bool) {
	for i := 0; i < len(m.entries); i++ {
		ek := m.entries[i].k
		if ek == deletedMapKey {
			continue
		}
		var k K
		if kv, ok := ek.(K); ok {
			k = kv
		} else {
			k = As[K](ek)
		}
		ev := m.entries[i].v
		var v V
		if vv, ok := ev.(V); ok {
			v = vv
		} else {
			v = As[V](ev)
		}
		if !f(k, v) {
			return
		}
	}
}

// OrderedSet is a JavaScript Set: iteration follows insertion order.
type OrderedSet[T any] struct {
	orderedSetCore
}

// NewSet builds a Set from initial values.
func NewSet[T any](values ...T) *OrderedSet[T] {
	s := &OrderedSet[T]{}
	for _, v := range values {
		s.m.setKV(v, struct{}{})
	}
	return s
}

// Add is Set.prototype.add.
func (s *OrderedSet[T]) Add(v T) *OrderedSet[T] {
	s.m.setKV(v, struct{}{})
	return s
}

// Has is Set.prototype.has.
func (s *OrderedSet[T]) Has(v T) bool {
	if vs, ok := any(v).(string); ok {
		return s.m.findStr(vs) >= 0
	}
	return s.m.hasKey(v)
}

// Delete is Set.prototype.delete.
func (s *OrderedSet[T]) Delete(v T) bool { return s.m.deleteKey(v) }

// All iterates the values in insertion order, as for-of over a Set does.
func (s *OrderedSet[T]) All() func(yield func(T) bool) {
	return func(yield func(T) bool) {
		for i := 0; i < len(s.m.entries); i++ {
			ek := s.m.entries[i].k
			if ek == deletedMapKey {
				continue
			}
			var k T
			if kv, ok := ek.(T); ok {
				k = kv
			} else {
				k = As[T](ek)
			}
			if !yield(k) {
				return
			}
		}
	}
}

// Values copies the values into a slice, for spreading.
func (s *OrderedSet[T]) Values() []T {
	var out []T
	for v := range s.All() {
		out = append(out, v)
	}
	return out
}

// NewSetFromString creates a Set of single-character strings from s (new Set("abc")).
func NewSetFromString(s string) *OrderedSet[string] {
	return NewSet(StrChars(s)...)
}

type iterBase struct {
	pos int
}

type iterCoreProvider interface {
	iterBasePtr() *iterBase
}

func (b *iterBase) iterBasePtr() *iterBase { return b }

//go:noinline
func iterValuesReflect(v Value) []Value {
	b := v.(iterCoreProvider).iterBasePtr()
	s := reflect.ValueOf(v).Elem().Field(0)
	pos := b.pos
	n := s.Len()
	if pos >= n {
		return nil
	}
	out := make([]Value, n-pos)
	for i := pos; i < n; i++ {
		out[i-pos] = s.Index(i).Interface()
	}
	return out
}

// Iter is a stateful JavaScript iterator returned by Map.keys() / Map.values() / Set.values().
type Iter[T any] struct {
	Items []T
	iterBase
}

func (it *Iter[T]) Next() *GenResult[T] {
	if it.pos >= len(it.Items) {
		var zero T
		return &GenResult[T]{Value: zero, Done: true}
	}
	v := it.Items[it.pos]
	it.pos++
	return &GenResult[T]{Value: v, Done: false}
}

func (it *Iter[T]) Values() []T { return it.Items[it.pos:] }

func (m *OrderedMap[K, V]) KeysIter() *Iter[K]   { return &Iter[K]{Items: m.KeysArray().Items} }
func (m *OrderedMap[K, V]) ValuesIter() *Iter[V] { return &Iter[V]{Items: m.ValuesArray().Items} }
func (m *OrderedMap[K, V]) Clone() *OrderedMap[K, V] {
	out := NewMap[K, V]()
	if m.size > mapSmallCap {
		if m.strIndex != nil {
			out.strIndex = make(map[string]int, m.size)
		} else {
			out.index = make(map[any]int, m.size)
		}
		out.entries = make([]mapEntry, 0, m.size)
	}
	for i := range m.entries {
		if m.entries[i].k != deletedMapKey {
			out.orderedMapCore.setKV(m.entries[i].k, m.entries[i].v)
		}
	}
	return out
}
func NewIter[T any](items []T) *Iter[T]       { return &Iter[T]{Items: items} }
func (s *OrderedSet[T]) ValuesIter() *Iter[T] { return &Iter[T]{Items: s.Values()} }

// IterToSlice collects elements of an arbitrary JS iterable and converts each via conv.
func IterToSlice[T any](v Value, conv func(Value) T) []T {
	raw := IterValues(v)
	out := make([]T, len(raw))
	for i, x := range raw {
		out[i] = conv(x)
	}
	return out
}

// ConvertMap copies a Map converting keys and values (a Map<K, V> seen as a
// Map of other Go element types).
func ConvertMap[K1 any, V1 any, K2 any, V2 any](m *OrderedMap[K1, V1], kc func(K1) K2, vc func(V1) V2) *OrderedMap[K2, V2] {
	if m == nil {
		return nil
	}
	// One storage, seen with other key and value types (as JavaScript
	// has one Map): typed reads convert each value (Get).
	_, _ = kc, vc
	return (*OrderedMap[K2, V2])(unsafe.Pointer(&m.orderedMapCore))
}

// valueIter is a DynIter over a fixed list (a non-generic Iter, for
// built-in iterables such as Headers).
type valueIter struct {
	items []Value
	pos   int
}

func (it *valueIter) nextDyn() (Value, bool) {
	if it.pos >= len(it.items) {
		return nil, false
	}
	v := it.items[it.pos]
	it.pos++
	return v, true
}

func (it *valueIter) closeDyn() {}

// NewValueIter iterates items dynamically.
func NewValueIter(items []Value) DynIter { return &valueIter{items: items} }

// ForEach is Map.prototype.forEach: f(value, key, map) for the live entries.
func (m *OrderedMap[K, V]) ForEach(f func(V, K, *OrderedMap[K, V])) {
	m.Entries(func(k K, v V) bool { f(v, k, m); return true })
}

// ForEach is Set.prototype.forEach: f(value, value, set) for the live values.
func (s *OrderedSet[T]) ForEach(f func(T, T, *OrderedSet[T])) {
	for v := range s.All() {
		f(v, v, s)
	}
}

func (m *orderedMapCore) jsToStringTag() string { return "Map" }
func (s *OrderedSet[T]) jsToStringTag() string  { return "Set" }

// nextValue is it.next() through rt.Value (a Map or Set iterator read as a
// generator, generatorOf).
func (it *Iter[T]) nextValue() (Value, bool) {
	if it.pos >= len(it.Items) {
		return nil, false
	}
	it.pos++
	return it.Items[it.pos-1], true
}
