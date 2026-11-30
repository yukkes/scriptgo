package rt

import (
	"reflect"
	"sort"
	"strings"
)

// Array is a JavaScript array of T. Arrays are reference values, so generated
// code always holds *Array[T].
type Array[T any] struct {
	Items []T
}

// NewArray builds an array from its elements.
func NewArray[T any](items ...T) *Array[T] {
	return &Array[T]{Items: items}
}

// Length is the length property.
func (a *Array[T]) Length() float64 { return float64(len(a.Items)) }

// SetLength truncates or extends the array to n elements (arr.length = n).
func (a *Array[T]) SetLength(n float64) {
	k := int(n)
	if k < 0 {
		return
	}
	if k <= len(a.Items) {
		a.Items = a.Items[:k]
		return
	}
	for len(a.Items) < k {
		var zero T
		a.Items = append(a.Items, zero)
	}
}

// At reads a[i]; an index out of range yields the zero value of T, which the
// generator only allows where T has a nullish zero value.
func (a *Array[T]) At(i float64) T {
	n := int(i)
	if float64(n) != i || n < 0 || n >= len(a.Items) {
		var zero T
		return zero
	}
	return a.Items[n]
}

// Set writes a[i], growing the array as JavaScript does.
func (a *Array[T]) Set(i float64, v T) {
	n := int(i)
	for len(a.Items) <= n {
		var zero T
		a.Items = append(a.Items, zero)
	}
	a.Items[n] = v
}

// Push appends values and returns the new length.
func (a *Array[T]) Push(vs ...T) float64 {
	a.Items = append(a.Items, vs...)
	return a.Length()
}

// Pop removes the last element.
func (a *Array[T]) Pop() T {
	var zero T
	if len(a.Items) == 0 {
		return zero
	}
	v := a.Items[len(a.Items)-1]
	a.Items = a.Items[:len(a.Items)-1]
	return v
}

// Shift removes the first element.
func (a *Array[T]) Shift() T {
	var zero T
	if len(a.Items) == 0 {
		return zero
	}
	v := a.Items[0]
	a.Items = a.Items[1:]
	return v
}

// Unshift prepends values and returns the new length.
func (a *Array[T]) Unshift(vs ...T) float64 {
	if len(vs) > 0 {
		a.Items = append(append([]T(nil), vs...), a.Items...)
	}
	return a.Length()
}

// Reverse reverses the array in place and returns it.
func (a *Array[T]) Reverse() *Array[T] {
	for i, j := 0, len(a.Items)-1; i < j; i, j = i+1, j-1 {
		a.Items[i], a.Items[j] = a.Items[j], a.Items[i]
	}
	return a
}

// Sort sorts the array stably in place and returns it.
func (a *Array[T]) Sort(cmp ...func(T, T) float64) *Array[T] {
	if len(cmp) > 0 && cmp[0] != nil {
		f := cmp[0]
		sort.SliceStable(a.Items, func(i, j int) bool {
			return f(a.Items[i], a.Items[j]) < 0
		})
	} else {
		sort.SliceStable(a.Items, func(i, j int) bool {
			return ToString(any(a.Items[i])) < ToString(any(a.Items[j]))
		})
	}
	return a
}

// Splice removes deleteCount elements starting at start, inserts items, and
// returns the removed elements.
func (a *Array[T]) Splice(start float64, hasCount bool, deleteCount float64, items ...T) *Array[T] {
	n := len(a.Items)
	s := int(start)
	if start < 0 {
		s = n + int(start)
	}
	if s < 0 {
		s = 0
	}
	if s > n {
		s = n
	}
	dc := n - s
	if hasCount {
		dc = int(deleteCount)
		if dc < 0 {
			dc = 0
		}
		if dc > n-s {
			dc = n - s
		}
	}
	removed := append([]T(nil), a.Items[s:s+dc]...)
	next := make([]T, 0, n-dc+len(items))
	next = append(next, a.Items[:s]...)
	next = append(next, items...)
	next = append(next, a.Items[s+dc:]...)
	a.Items = next
	return &Array[T]{Items: removed}
}

// Find returns the first matching element, or undefined.
func (a *Array[T]) Find(f func(T, float64) bool) Value {
	for i, v := range a.Items {
		if f(v, float64(i)) {
			return v
		}
	}
	return Undefined
}

// FindIndex returns the index of the first matching element, or -1.
func (a *Array[T]) FindIndex(f func(T, float64) bool) float64 {
	for i, v := range a.Items {
		if f(v, float64(i)) {
			return float64(i)
		}
	}
	return -1
}

// FindLastIndex returns the index of the last matching element, or -1.
func (a *Array[T]) FindLastIndex(f func(T, float64) bool) float64 {
	for i := len(a.Items) - 1; i >= 0; i-- {
		if f(a.Items[i], float64(i)) {
			return float64(i)
		}
	}
	return -1
}

// Fill fills elements from start to end with v and returns the array.
func (a *Array[T]) Fill(v T, bounds ...float64) *Array[T] {
	start, end := sliceBounds(len(a.Items), bounds)
	for i := start; i < end; i++ {
		a.Items[i] = v
	}
	return a
}

// FlatMap is Array.prototype.flatMap.
func FlatMap[T, U any](a *Array[T], f func(T, float64) *Array[U]) *Array[U] {
	out := []U{}
	for i, v := range a.Items {
		if sub := f(v, float64(i)); sub != nil {
			out = append(out, sub.Items...)
		}
	}
	return &Array[U]{Items: out}
}

// IsArray is Array.isArray.
func IsArray(v Value) bool {
	_, ok := v.(arrayLike)
	return ok
}

// ArrayFromString splits a string into its Unicode code points (Array.from(s)).
func ArrayFromString(s string) *Array[string] {
	out := []string{}
	for _, r := range s {
		out = append(out, string(r))
	}
	return &Array[string]{Items: out}
}

// Map is Array.prototype.map.
func Map[T, U any](a *Array[T], f func(T, float64) U) *Array[U] {
	out := make([]U, len(a.Items))
	for i, v := range a.Items {
		out[i] = f(v, float64(i))
	}
	return &Array[U]{Items: out}
}

// Filter is Array.prototype.filter.
func (a *Array[T]) Filter(f func(T, float64) bool) *Array[T] {
	out := []T{}
	for i, v := range a.Items {
		if f(v, float64(i)) {
			out = append(out, v)
		}
	}
	return &Array[T]{Items: out}
}

// FilterAs is Array.prototype.filter with a TypeScript type predicate narrowing T -> U.
func FilterAs[T, U any](a *Array[T], f func(T, float64) bool, conv func(T) U) *Array[U] {
	out := []U{}
	for i, v := range a.Items {
		if f(v, float64(i)) {
			out = append(out, conv(v))
		}
	}
	return &Array[U]{Items: out}
}

// ForEach is Array.prototype.forEach.
func (a *Array[T]) ForEach(f func(T, float64)) {
	for i, v := range a.Items {
		f(v, float64(i))
	}
}

// Some is Array.prototype.some.
func (a *Array[T]) Some(f func(T, float64) bool) bool {
	for i, v := range a.Items {
		if f(v, float64(i)) {
			return true
		}
	}
	return false
}

// Every is Array.prototype.every.
func (a *Array[T]) Every(f func(T, float64) bool) bool {
	for i, v := range a.Items {
		if !f(v, float64(i)) {
			return false
		}
	}
	return true
}

// Reduce is Array.prototype.reduce with an initial value.
func Reduce[T, U any](a *Array[T], f func(U, T, float64) U, init U) U {
	acc := init
	for i, v := range a.Items {
		acc = f(acc, v, float64(i))
	}
	return acc
}

// Slice is Array.prototype.slice.
func (a *Array[T]) Slice(args ...float64) *Array[T] {
	start, end := sliceBounds(len(a.Items), args)
	out := append([]T(nil), a.Items[start:end]...)
	return &Array[T]{Items: out}
}

// Join is Array.prototype.join.
func (a *Array[T]) Join(sep ...string) string {
	s := ","
	if len(sep) > 0 {
		s = sep[0]
	}
	parts := make([]string, len(a.Items))
	for i, v := range a.Items {
		if !IsNullish(any(v)) {
			parts[i] = ToString(any(v))
		}
	}
	return strings.Join(parts, s)
}

// JSString makes String(array) and template literals print like JavaScript.
func (a *Array[T]) JSString() string { return a.Join() }

// IndexOf is Array.prototype.indexOf.
func (a *Array[T]) IndexOf(v T) float64 {
	for i, x := range a.Items {
		if StrictEquals(any(x), any(v)) {
			return float64(i)
		}
	}
	return -1
}

// Includes is Array.prototype.includes.
func (a *Array[T]) Includes(v T) bool { return a.IndexOf(v) >= 0 }

func sliceBounds(n int, args []float64) (int, int) {
	clamp := func(x float64) int {
		i := int(x)
		if x < 0 {
			i = n + int(x)
		}
		if i < 0 {
			return 0
		}
		if i > n {
			return n
		}
		return i
	}
	start, end := 0, n
	if len(args) > 0 {
		start = clamp(args[0])
	}
	if len(args) > 1 {
		end = clamp(args[1])
	}
	if end < start {
		end = start
	}
	return start, end
}

type funcKey struct{ ptr uintptr }

func mapKey(k any) any {
	if k == nil {
		return nil
	}
	switch k.(type) {
	case string, float64, bool, int:
		return k
	}
	rv := reflect.ValueOf(k)
	switch rv.Kind() {
	case reflect.Func:
		return funcKey{ptr: rv.Pointer()}
	case reflect.Slice, reflect.Map:
		return funcKey{ptr: rv.Pointer()}
	}
	return k
}

// OrderedMap is a JavaScript Map: iteration follows insertion order.
type OrderedMap[K any, V any] struct {
	index map[any]int
	keys  []K
	vals  []V
	live  []bool
	size  int
}

// NewMap builds an empty Map.
func NewMap[K any, V any]() *OrderedMap[K, V] {
	return &OrderedMap[K, V]{index: map[any]int{}}
}

// Size is the size property.
func (m *OrderedMap[K, V]) Size() float64 { return float64(m.size) }

// Get is Map.prototype.get; a missing key yields the zero value.
func (m *OrderedMap[K, V]) Get(k K) V {
	if i, ok := m.index[mapKey(k)]; ok {
		return m.vals[i]
	}
	var zero V
	return zero
}

// GetValue is Map.prototype.get returning Value, so missing keys yield undefined
// even when V is a primitive type such as float64 or string.
func (m *OrderedMap[K, V]) GetValue(k K) Value {
	if i, ok := m.index[mapKey(k)]; ok {
		return m.vals[i]
	}
	return Undefined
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
	_, ok := m.index[mapKey(k)]
	return ok
}

// Set is Map.prototype.set.
func (m *OrderedMap[K, V]) Set(k K, v V) *OrderedMap[K, V] {
	mk := mapKey(k)
	if i, ok := m.index[mk]; ok {
		m.vals[i] = v
		return m
	}
	m.index[mk] = len(m.keys)
	m.keys = append(m.keys, k)
	m.vals = append(m.vals, v)
	m.live = append(m.live, true)
	m.size++
	return m
}

// Delete is Map.prototype.delete.
func (m *OrderedMap[K, V]) Delete(k K) bool {
	mk := mapKey(k)
	i, ok := m.index[mk]
	if !ok {
		return false
	}
	delete(m.index, mk)
	m.live[i] = false
	var zero V
	m.vals[i] = zero
	m.size--
	return true
}

// Entries visits the live entries in insertion order, including entries added
// during the visit, as a for-of over a Map does.
func (m *OrderedMap[K, V]) Entries(f func(K, V) bool) {
	for i := 0; i < len(m.keys); i++ {
		if m.live[i] && !f(m.keys[i], m.vals[i]) {
			return
		}
	}
}

// ArrayElem reads a[i] as JavaScript does where the program tests the result
// for undefined: an index out of range yields undefined, not the zero value.
func ArrayElem[T any](a *Array[T], i float64) Value {
	n := int(i)
	if float64(n) != i || n < 0 || n >= len(a.Items) {
		return Undefined
	}
	return a.Items[n]
}

// OrderedSet is a JavaScript Set: iteration follows insertion order.
type OrderedSet[T any] struct {
	m *OrderedMap[T, struct{}]
}

// NewSet builds a Set from initial values.
func NewSet[T any](values ...T) *OrderedSet[T] {
	s := &OrderedSet[T]{m: NewMap[T, struct{}]()}
	for _, v := range values {
		s.m.Set(v, struct{}{})
	}
	return s
}

// Size is the size property.
func (s *OrderedSet[T]) Size() float64 { return s.m.Size() }

// Add is Set.prototype.add.
func (s *OrderedSet[T]) Add(v T) *OrderedSet[T] {
	s.m.Set(v, struct{}{})
	return s
}

// Has is Set.prototype.has.
func (s *OrderedSet[T]) Has(v T) bool { return s.m.Has(v) }

// Delete is Set.prototype.delete.
func (s *OrderedSet[T]) Delete(v T) bool { return s.m.Delete(v) }

// Clear is Set.prototype.clear.
func (s *OrderedSet[T]) Clear() { *s.m = *NewMap[T, struct{}]() }

// All iterates the values in insertion order, as for-of over a Set does.
func (s *OrderedSet[T]) All() func(yield func(T) bool) {
	return func(yield func(T) bool) {
		s.m.Entries(func(k T, _ struct{}) bool { return yield(k) })
	}
}

// Values copies the values into a slice, for spreading.
func (s *OrderedSet[T]) Values() []T {
	var out []T
	s.m.Entries(func(k T, _ struct{}) bool { out = append(out, k); return true })
	return out
}

func (s *OrderedSet[T]) inspectSet() []Value {
	var out []Value
	s.m.Entries(func(k T, _ struct{}) bool { out = append(out, k); return true })
	return out
}

// Clear is Map.prototype.clear.
func (m *OrderedMap[K, V]) Clear() { *m = *NewMap[K, V]() }

// Concat builds an array from the parts of a spread array literal.
func Concat[T any](parts ...[]T) *Array[T] {
	var out []T
	for _, p := range parts {
		out = append(out, p...)
	}
	if out == nil {
		out = []T{}
	}
	return &Array[T]{Items: out}
}

// ToValues converts a typed slice into []Value for spreading into variadic Value calls.
func ToValues[T any](xs []T) []Value {
	out := make([]Value, len(xs))
	for i, x := range xs {
		out[i] = x
	}
	return out
}

func (a *Array[T]) getIndexDyn(k Value) Value {
	return ArrayElem(a, ToNumber(k))
}

func (a *Array[T]) setIndexDyn(k Value, val Value) {
	if v, ok := val.(T); ok {
		a.Set(ToNumber(k), v)
	}
}

func (a *Array[T]) iterValuesDyn() []Value {
	return ToValues(a.Items)
}

func (s *OrderedSet[T]) iterValuesDyn() []Value {
	return s.inspectSet()
}

// NewSetFromString creates a Set of single-character strings from s (new Set("abc")).
func NewSetFromString(s string) *OrderedSet[string] {
	return NewSet(StrChars(s)...)
}

// ArrayFromLen implements Array.from({ length: n }, mapFn?).
func ArrayFromLen[T any](length float64, mapFn func(Value, float64) T) *Array[T] {
	n := int(length)
	if n < 0 {
		n = 0
	}
	out := make([]T, n)
	if mapFn != nil {
		for i := 0; i < n; i++ {
			out[i] = mapFn(Undefined, float64(i))
		}
	}
	return &Array[T]{Items: out}
}

// Iter is a stateful JavaScript iterator returned by Map.keys() / Map.values() / Set.values().
type Iter[T any] struct {
	Items []T
	pos   int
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

func (it *Iter[T]) Values() []T            { return it.Items[it.pos:] }
func (it *Iter[T]) iterValuesDyn() []Value { return ToValues(it.Items[it.pos:]) }

func (m *OrderedMap[K, V]) KeysIter() *Iter[K]   { return &Iter[K]{Items: m.KeysArray().Items} }
func (m *OrderedMap[K, V]) ValuesIter() *Iter[V] { return &Iter[V]{Items: m.ValuesArray().Items} }
func (m *OrderedMap[K, V]) EntriesIter() *Iter[*Array[Value]] {
	var out []*Array[Value]
	m.Entries(func(k K, v V) bool {
		out = append(out, NewArray[Value](k, v))
		return true
	})
	return &Iter[*Array[Value]]{Items: out}
}
func (m *OrderedMap[K, V]) iterValuesDyn() []Value {
	var out []Value
	m.Entries(func(k K, v V) bool {
		out = append(out, NewArray[Value](k, v))
		return true
	})
	return out
}
func (m *OrderedMap[K, V]) Clone() *OrderedMap[K, V] {
	out := NewMap[K, V]()
	m.Entries(func(k K, v V) bool {
		out.Set(k, v)
		return true
	})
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

// ArrayAsValues copies a typed array into an array of dynamic values; a nil
// array stays nil.
func ArrayAsValues[T any](a *Array[T]) *Array[Value] {
	if a == nil {
		return nil
	}
	return NewArray[Value](ToValues(a.Items)...)
}

// ConvertMap copies a Map into one with other key/value Go types (a typed
// view of the same entries, in order).
func ConvertMap[K1, V1, K2, V2 any](m *OrderedMap[K1, V1], fk func(K1) K2, fv func(V1) V2) *OrderedMap[K2, V2] {
	if m == nil {
		return nil
	}
	out := NewMap[K2, V2]()
	for k, v := range m.All() {
		out.Set(fk(k), fv(v))
	}
	return out
}

// ConvertRecord copies a Record into one with another value Go type.
func ConvertRecord[V1, V2 any](r *Record[V1], fv func(V1) V2) *Record[V2] {
	if r == nil {
		return nil
	}
	keys := r.keys()
	vals := make([]V2, len(keys))
	for i, k := range keys {
		vals[i] = fv(r.Get(k))
	}
	return NewRecord[V2](keys, vals)
}

// MapKeepNil is Map for converting an optional array value: nil stays nil.
func MapKeepNil[T, U any](a *Array[T], f func(T, float64) U) *Array[U] {
	if a == nil {
		return nil
	}
	return Map(a, f)
}

// ItemsOf returns an array's elements; a nil (undefined) array has none, as
// `new Set(undefined)` and `new Map(undefined)` expect.
func ItemsOf[T any](a *Array[T]) []T {
	if a == nil {
		return nil
	}
	return a.Items
}

// FlatMapAny is Array.prototype.flatMap for callbacks whose result may be an
// array (flattened one level) or a single value (kept as one element).
func FlatMapAny[T, U any](a *Array[T], f func(T, float64) Value, conv func(Value) U) *Array[U] {
	var out []U
	for i, v := range a.Items {
		r := f(v, float64(i))
		if al, ok := r.(arrayLike); ok && !isNilPointer(r) {
			for _, x := range al.inspectValues() {
				out = append(out, conv(x))
			}
			continue
		}
		out = append(out, conv(r))
	}
	return &Array[U]{Items: out}
}
