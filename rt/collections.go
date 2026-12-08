package rt

import (
	"math"
	"reflect"
	"sort"
	"unsafe"
)

// ReadonlyArray is a zero-copy read-only view over any *Array[T].
type ReadonlyArray interface {
	Length() float64
	AtValue(i float64) Value
}

// AsReadonlyArray wraps a typed *Array[T] as a ReadonlyArray, returning a true
// nil interface when a == nil so callers can test `arr != nil` directly.
func AsReadonlyArray[T any](a *Array[T]) ReadonlyArray {
	if a == nil {
		return nil
	}
	return a
}

// ReadonlyArrayFromDyn converts a dynamic Value to a ReadonlyArray without
// copying when v is already any *Array[T].
func ReadonlyArrayFromDyn(v Value) ReadonlyArray {
	if v == nil || v == Undefined || v == Null || isNilPointer(v) {
		return nil
	}
	if ra, ok := v.(ReadonlyArray); ok {
		return ra
	}
	if vals, ok := asArrayValues(v); ok {
		return &Array[Value]{Items: vals}
	}
	return &Array[Value]{Items: []Value{v}}
}

// Array is a JavaScript array of T. Arrays are reference values, so generated
// code always holds *Array[T].
//
// Items holds the elements. A sparse array (see sparseTail) keeps only its
// dense prefix there: code outside the methods that handle the sparse form
// reads the elements through Dense.
type Array[T any] struct {
	Items   []T
	expando *Object
	origin  Value // source array when this Array is a small converted view (len <= 64)
	sparse  *sparseTail[T]
	holes   *holeBits
}

// sparseTail holds a sparse array's elements past its dense prefix Items, as
// JavaScript engines keep an array written far past its end: a[100000] = x on
// an empty array stores one element, not 100001. At, Set, Length and SetLength
// read and write it in place; every other operation first makes the array
// dense.
type sparseTail[T any] struct {
	m      map[int]T
	length int // the array's length, > len(Items)
}

// sparseGap is how far past the end a write must land to make the array sparse
// (V8 switches to dictionary elements past a similar gap).
const sparseGap = 1024

func (*Array[T]) isGoArray() {}

func (a *Array[T]) holeSlot() **holeBits { return &a.holes }

func (a *Array[T]) hasIndex(i int) bool {
	if a == nil || i < 0 {
		return false
	}
	if i < len(a.Items) {
		return a.holes == nil || !a.holes.has(i)
	}
	if a.sparse != nil && i < a.sparse.length {
		_, ok := a.sparse.m[i]
		return ok
	}
	return false
}

func (a *Array[T]) sparseKeys() (int, []int, bool) {
	if a == nil || a.sparse == nil {
		return 0, nil, false
	}
	tail := make([]int, 0, len(a.sparse.m))
	for k := range a.sparse.m {
		tail = append(tail, k)
	}
	return len(a.Items), tail, true
}

func (a *Array[T]) deleteIndex(i int) {
	if a == nil || i < 0 {
		return
	}
	if i < len(a.Items) {
		var zero T
		a.Items[i] = zero
		if a.holes == nil {
			a.holes = &holeBits{}
		}
		a.holes.mark(i)
		return
	}
	if a.sparse != nil {
		delete(a.sparse.m, i)
	}
}

func (a *Array[T]) markHoleRange(lo, hi int) {
	if lo >= hi {
		return
	}
	if a.holes == nil {
		a.holes = &holeBits{}
	}
	a.holes.markRange(lo, hi)
}

// Dense returns the elements as one slice, making a sparse array dense first.
// It is the way to read Items when the array may be sparse.
func (a *Array[T]) Dense() []T {
	if a.sparse != nil {
		a.densify()
	}
	return a.Items
}

func (a *Array[T]) dense() {
	if a != nil && a.sparse != nil {
		a.densify()
	}
}

func (a *Array[T]) ensureDense() { a.dense() }

//go:noinline
func (a *Array[T]) densify() {
	s := a.sparse
	a.sparse = nil
	items := a.Items
	n := len(items)
	if cap(items) < s.length {
		grown := make([]T, s.length)
		copy(grown, items)
		items = grown
	} else {
		items = items[:s.length]
		clear(items[n:])
	}
	if s.length > n {
		a.markHoleRange(n, s.length)
	}
	for k, v := range s.m {
		items[k] = v
		if a.holes != nil && a.holes.clear(k) {
			a.holes = nil
		}
	}
	a.Items = items
}

//go:noinline
func (a *Array[T]) setSparse(n int, v T) {
	s := a.sparse
	if s == nil {
		s = &sparseTail[T]{m: map[int]T{}, length: len(a.Items)}
		a.sparse = s
	}
	if n >= s.length {
		s.length = n + 1
	}
	if n != len(a.Items) {
		s.m[n] = v
		// Mostly filled in: dense is smaller and faster.
		if len(s.m) > 64 && len(s.m)*2 > s.length-len(a.Items) {
			a.densify()
		}
		return
	}
	// Writing at the end of the prefix extends it, taking over what follows.
	a.Items = append(a.Items, v)
	for {
		x, ok := s.m[len(a.Items)]
		if !ok {
			break
		}
		delete(s.m, len(a.Items))
		a.Items = append(a.Items, x)
	}
	if len(a.Items) >= s.length {
		a.Items = a.Items[:s.length]
		a.sparse = nil
	}
}

// sparseAt is a[n] for n past the dense prefix.
func (a *Array[T]) sparseAt(n int) (T, bool) {
	if a.sparse == nil {
		var zero T
		return zero, false
	}
	v, ok := a.sparse.m[n]
	return v, ok
}

func (a *Array[T]) expandoSlot() **Object {
	if a == nil {
		return nil
	}
	return &a.expando
}

func (a *Array[T]) viewOrigin() Value {
	if a == nil {
		return nil
	}
	return a.origin
}

func (a *Array[T]) setViewOrigin(v Value) bool {
	if a == nil || a.sparse != nil || len(a.Items) > 64 {
		return false
	}
	a.origin = v
	return true
}

func (a *Array[T]) viewLen() int {
	if a == nil {
		return 0
	}
	a.dense()
	return len(a.Items)
}

// NewArray builds an array from its elements.
func NewArray[T any](items ...T) *Array[T] {
	return &Array[T]{Items: items}
}

// Length is the length property.
func (a *Array[T]) Length() float64 {
	if a.sparse != nil {
		return float64(a.sparse.length)
	}
	return float64(len(a.Items))
}

// SetLength truncates or extends the array to n elements (arr.length = n).
func (a *Array[T]) SetLength(n float64) {
	k := int(n)
	if k < 0 {
		return
	}
	if k <= len(a.Items) {
		a.Items = a.Items[:k]
		a.sparse = nil
		if a.holes != nil && a.holes.truncate(k) {
			a.holes = nil
		}
		return
	}
	if s := a.sparse; s != nil {
		for i := range s.m {
			if i >= k {
				delete(s.m, i)
			}
		}
		s.length = k
		return
	}
	if k-len(a.Items) > sparseGap {
		a.sparse = &sparseTail[T]{m: map[int]T{}, length: k}
		return
	}
	a.markHoleRange(len(a.Items), k)
	for len(a.Items) < k {
		var zero T
		a.Items = append(a.Items, zero)
	}
}

// At reads a[i]; an index out of range yields the zero value of T, which the
// generator only allows where T has a nullish zero value.
func (a *Array[T]) At(i float64) T {
	n := int(i)
	if float64(n) != i || n < 0 {
		var zero T
		return zero
	}
	if n >= len(a.Items) {
		v, _ := a.sparseAt(n)
		return v
	}
	return a.Items[n]
}

// AtValue reads a[i] as a dynamic Value, returning Undefined out of range or on a hole.
func (a *Array[T]) AtValue(i float64) Value {
	n := int(i)
	if float64(n) != i || n < 0 {
		return Undefined
	}
	if n >= len(a.Items) {
		if v, ok := a.sparseAt(n); ok {
			return v
		}
		return Undefined
	}
	if a.holes != nil && a.holes.has(n) {
		return Undefined
	}
	return a.Items[n]
}

// AtOpt reads a[i] as T | undefined: undefined (None) out of range or on a hole.
func (a *Array[T]) AtOpt(i float64) Opt[T] {
	n := int(i)
	if float64(n) != i || n < 0 {
		return Opt[T]{}
	}
	if n >= len(a.Items) {
		if v, ok := a.sparseAt(n); ok {
			return Some(v)
		}
		return Opt[T]{}
	}
	if a.holes != nil && a.holes.has(n) {
		return Opt[T]{}
	}
	return Some(a.Items[n])
}

// Set writes a[i], growing the array as JavaScript does.
func (a *Array[T]) Set(i float64, v T) {
	n := int(i)
	if n < 0 {
		return
	}
	if n < len(a.Items) {
		a.Items[n] = v
		if a.holes != nil && a.holes.clear(n) {
			a.holes = nil
		}
		return
	}
	if a.sparse != nil || n-len(a.Items) > sparseGap {
		a.setSparse(n, v)
		return
	}
	if n > len(a.Items) {
		a.markHoleRange(len(a.Items), n)
	}
	for len(a.Items) <= n {
		var zero T
		a.Items = append(a.Items, zero)
	}
	a.Items[n] = v
}

// Push appends values and returns the new length.
func (a *Array[T]) Push(vs ...T) float64 {
	a.dense()
	a.Items = append(a.Items, vs...)
	return a.Length()
}

// Pop removes the last element.
func (a *Array[T]) Pop() T {
	a.dense()
	var zero T
	if len(a.Items) == 0 {
		return zero
	}
	last := len(a.Items) - 1
	v := a.Items[last]
	a.Items = a.Items[:last]
	if a.holes != nil && a.holes.clear(last) {
		a.holes = nil
	}
	return v
}

// PopOpt is pop() of an array of a value type: None when empty or a hole.
func (a *Array[T]) PopOpt() Opt[T] {
	a.dense()
	if len(a.Items) == 0 {
		return Opt[T]{}
	}
	last := len(a.Items) - 1
	isHole := a.holes != nil && a.holes.has(last)
	v := a.Pop()
	if isHole {
		return Opt[T]{}
	}
	return Some(v)
}

// ShiftOpt is shift() of an array of a value type: None when empty or a hole.
func (a *Array[T]) ShiftOpt() Opt[T] {
	a.dense()
	if len(a.Items) == 0 {
		return Opt[T]{}
	}
	isHole := a.holes != nil && a.holes.has(0)
	v := a.Shift()
	if isHole {
		return Opt[T]{}
	}
	return Some(v)
}

// Shift removes the first element.
func (a *Array[T]) Shift() T {
	a.dense()
	a.holes = nil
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
	a.dense()
	a.holes = nil
	if len(vs) > 0 {
		a.Items = append(append([]T(nil), vs...), a.Items...)
	}
	return a.Length()
}

// Reverse reverses the array in place and returns it.
func (a *Array[T]) Reverse() *Array[T] {
	a.dense()
	a.holes = nil
	for i, j := 0, len(a.Items)-1; i < j; i, j = i+1, j-1 {
		a.Items[i], a.Items[j] = a.Items[j], a.Items[i]
	}
	return a
}

// Sort sorts the array stably in place and returns it.
func (a *Array[T]) Sort(cmp ...func(T, T) float64) *Array[T] {
	a.dense()
	a.holes = nil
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
	return a.splice(start, hasCount, deleteCount, true, items)
}

// SpliceVoid is Splice when the returned array of removed elements is unused.
func (a *Array[T]) SpliceVoid(start float64, hasCount bool, deleteCount float64, items ...T) {
	a.splice(start, hasCount, deleteCount, false, items)
}

func (a *Array[T]) splice(start float64, hasCount bool, deleteCount float64, keepRemoved bool, items []T) *Array[T] {
	a.dense()
	a.holes = nil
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
	var removed []T
	if keepRemoved && dc > 0 {
		removed = append([]T(nil), a.Items[s:s+dc]...)
	}
	m := len(items)
	newLen := n - dc + m
	if m == 0 {
		if dc > 0 {
			copy(a.Items[s:], a.Items[s+dc:])
			clear(a.Items[newLen:n])
			a.Items = a.Items[:newLen]
		}
	} else if m == 1 {
		v0 := items[0]
		switch {
		case dc == 1:
			a.Items[s] = v0
		case dc > 1:
			copy(a.Items[s+1:], a.Items[s+dc:])
			a.Items[s] = v0
			clear(a.Items[newLen:n])
			a.Items = a.Items[:newLen]
		default: // dc == 0: pure 1-element insertion
			if newLen <= cap(a.Items) {
				a.Items = a.Items[:newLen]
				copy(a.Items[s+1:], a.Items[s:n])
				a.Items[s] = v0
			} else {
				newCap := cap(a.Items) * 2
				if newCap < 4 {
					newCap = 4
				}
				if newCap < newLen {
					newCap = newLen
				}
				next := make([]T, newLen, newCap)
				copy(next, a.Items[:s])
				next[s] = v0
				copy(next[s+1:], a.Items[s:])
				a.Items = next
			}
		}
	} else {
		// m > 1: check whether items aliases a.Items before mutating in place.
		aliases := false
		if cap(a.Items) > 0 {
			var elem T
			if sz := unsafe.Sizeof(elem); sz > 0 {
				aStart := uintptr(unsafe.Pointer(unsafe.SliceData(a.Items)))
				aEnd := aStart + uintptr(cap(a.Items))*sz
				iStart := uintptr(unsafe.Pointer(unsafe.SliceData(items)))
				aliases = iStart >= aStart && iStart < aEnd
			}
		}
		if aliases || newLen > cap(a.Items) {
			newCap := newLen
			if newLen > cap(a.Items) {
				if doubled := cap(a.Items) * 2; doubled > newCap {
					newCap = doubled
				}
				if newCap < 4 {
					newCap = 4
				}
			}
			next := make([]T, newLen, newCap)
			copy(next, a.Items[:s])
			copy(next[s:], items)
			copy(next[s+m:], a.Items[s+dc:])
			a.Items = next
		} else {
			if m > dc {
				a.Items = a.Items[:newLen]
				copy(a.Items[s+m:], a.Items[s+dc:n])
			} else if m < dc {
				copy(a.Items[s+m:], a.Items[s+dc:])
				clear(a.Items[newLen:n])
				a.Items = a.Items[:newLen]
			}
			copy(a.Items[s:], items)
		}
	}
	if !keepRemoved {
		return nil
	}
	return &Array[T]{Items: removed}
}

// Find returns the first matching element, or undefined.
func (a *Array[T]) Find(f func(T, float64) bool) Value {
	a.dense()
	for i, v := range a.Items {
		if f(v, float64(i)) {
			if a.holes != nil && a.holes.has(i) {
				return Undefined
			}
			return v
		}
	}
	return Undefined
}

// FindIndex returns the index of the first matching element, or -1.
func (a *Array[T]) FindIndex(f func(T, float64) bool) float64 {
	a.dense()
	for i, v := range a.Items {
		if f(v, float64(i)) {
			return float64(i)
		}
	}
	return -1
}

// FindLastIndex returns the index of the last matching element, or -1.
func (a *Array[T]) FindLastIndex(f func(T, float64) bool) float64 {
	a.dense()
	for i := len(a.Items) - 1; i >= 0; i-- {
		if f(a.Items[i], float64(i)) {
			return float64(i)
		}
	}
	return -1
}

// Fill fills elements from start to end with v and returns the array.
func (a *Array[T]) Fill(v T, bounds ...float64) *Array[T] {
	a.dense()
	start, end := sliceBounds(len(a.Items), bounds)
	for i := start; i < end; i++ {
		a.Items[i] = v
	}
	if a.holes != nil && a.holes.clearRange(start, end) {
		a.holes = nil
	}
	return a
}

// FlatMap is Array.prototype.flatMap.
func FlatMap[T, U any](a *Array[T], f func(T, float64) *Array[U]) *Array[U] {
	a.dense()
	out := []U{}
	for i, v := range a.Items {
		if a.holes != nil && a.holes.has(i) {
			continue
		}
		if sub := f(v, float64(i)); sub != nil {
			out = append(out, sub.Dense()...)
		}
	}
	return &Array[U]{Items: out}
}

// IsArray is Array.isArray.
func IsArray(v Value) bool {
	if r, ok := v.(interface{ arrayOrigin() bool }); ok {
		return r.arrayOrigin()
	}
	if _, ok := v.(goArray); ok {
		return !isNilPointer(v) // a nil *Array[T] is undefined
	}
	if ma, ok := v.(*MatchArray); ok {
		return ma != nil
	}
	return false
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
	if a == nil {
		// Converting an absent (undefined) array keeps it absent.
		return nil
	}
	a.dense()
	out := make([]U, len(a.Items))
	if a.holes == nil {
		for i, v := range a.Items {
			out[i] = f(v, float64(i))
		}
		return &Array[U]{Items: out}
	}
	var outHoles *holeBits
	for i, v := range a.Items {
		if a.holes != nil && a.holes.has(i) {
			if outHoles == nil {
				outHoles = &holeBits{}
			}
			outHoles.mark(i)
			continue
		}
		out[i] = f(v, float64(i))
	}
	return &Array[U]{Items: out, holes: outHoles}
}

// Filter is Array.prototype.filter.
func (a *Array[T]) Filter(f func(T, float64) bool) *Array[T] {
	a.dense()
	out := []T{}
	for i, v := range a.Items {
		if a.holes != nil && a.holes.has(i) {
			continue
		}
		if f(v, float64(i)) {
			out = append(out, v)
		}
	}
	return &Array[T]{Items: out}
}

// ForEach is Array.prototype.forEach.
func (a *Array[T]) ForEach(f func(T, float64)) {
	a.dense()
	for i, v := range a.Items {
		if a.holes != nil && a.holes.has(i) {
			continue
		}
		f(v, float64(i))
	}
}

// Some is Array.prototype.some.
func (a *Array[T]) Some(f func(T, float64) bool) bool {
	a.dense()
	for i, v := range a.Items {
		if a.holes != nil && a.holes.has(i) {
			continue
		}
		if f(v, float64(i)) {
			return true
		}
	}
	return false
}

// Every is Array.prototype.every.
func (a *Array[T]) Every(f func(T, float64) bool) bool {
	a.dense()
	for i, v := range a.Items {
		if a.holes != nil && a.holes.has(i) {
			continue
		}
		if !f(v, float64(i)) {
			return false
		}
	}
	return true
}

// Reduce is Array.prototype.reduce with an initial value.
func Reduce[T, U any](a *Array[T], f func(U, T, float64) U, init U) U {
	a.dense()
	acc := init
	for i, v := range a.Items {
		if a.holes != nil && a.holes.has(i) {
			continue
		}
		acc = f(acc, v, float64(i))
	}
	return acc
}

// Slice is Array.prototype.slice.
func (a *Array[T]) Slice(args ...float64) *Array[T] {
	a.dense()
	start, end := sliceBounds(len(a.Items), args)
	out := append([]T(nil), a.Items[start:end]...)
	return &Array[T]{Items: out, holes: a.holes.slice(start, end)}
}

// Join is Array.prototype.join.
func (a *Array[T]) Join(sep ...string) string {
	s := ","
	if len(sep) > 0 {
		s = sep[0]
	}
	return arrayJoinDyn(a, s)
}

// IndexOf is Array.prototype.indexOf.
func (a *Array[T]) IndexOf(v T) float64 {
	a.dense()
	for i, x := range a.Items {
		if a.holes != nil && a.holes.has(i) {
			continue
		}
		if StrictEquals(any(x), any(v)) {
			return float64(i)
		}
	}
	return -1
}

// Includes is Array.prototype.includes.
func (a *Array[T]) Includes(v T) bool {
	a.dense()
	target := any(v)
	targetUndef := IsUndefined(target)
	targetNaN := isNaNValue(target)
	for i, x := range a.Items {
		if a.holes != nil && a.holes.has(i) {
			if targetUndef {
				return true
			}
			continue
		}
		xv := any(x)
		if StrictEquals(xv, target) || (targetNaN && isNaNValue(xv)) {
			return true
		}
	}
	return false
}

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

// ArrayElem reads a[i] as JavaScript does where the program tests the result
// for undefined: an index out of range or a hole yields undefined, not the zero value.
func ArrayElem[T any](a *Array[T], i float64) Value {
	if a.sparse != nil || a.holes != nil {
		return a.AtValue(i)
	}
	n := int(i)
	if float64(n) != i || n < 0 || n >= len(a.Items) {
		return Undefined
	}
	return a.Items[n]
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

// NewSetFromString creates a Set of single-character strings from s (new Set("abc")).
func NewSetFromString(s string) *OrderedSet[string] {
	return NewSet(StrChars(s)...)
}

// ArrayWithLen implements new Array(n) / Array(n): an array of length n whose
// slots are holes.
func ArrayWithLen[T any](length float64) *Array[T] {
	n := int(length)
	if n <= 0 {
		return &Array[T]{}
	}
	if n > sparseGap {
		return &Array[T]{sparse: &sparseTail[T]{m: map[int]T{}, length: n}}
	}
	var h *holeBits
	if n <= 64 {
		h = &holeBits{w0: ^uint64(0) >> (64 - uint(n)), count: n}
	} else {
		h = &holeBits{}
		h.markRange(0, n)
	}
	return &Array[T]{Items: make([]T, n), holes: h}
}

// NewArrayHoles builds an array literal containing omitted elements (e.g. [1, , 3]).
func NewArrayHoles[T any](items []T, holeIndices ...int) *Array[T] {
	var h *holeBits
	if len(holeIndices) > 0 {
		h = &holeBits{}
		for _, idx := range holeIndices {
			h.mark(idx)
		}
	}
	return &Array[T]{Items: items, holes: h}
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

// ItemsOrNil is a.Items, or nil for an undefined (nil) array: new Set(x) and
// new Map(x) accept undefined.
func (a *Array[T]) ItemsOrNil() []T {
	if a == nil {
		return nil
	}
	return a.Dense()
}

// ToValueArray converts *Array[T] to *Array[Value]; an undefined (nil) array
// stays nil.
func ToValueArray[T any](a *Array[T]) *Array[Value] {
	if a == nil {
		return nil
	}
	a.dense()
	if a.origin != nil {
		if v, ok := arrayViewOf[Value](a, nil); ok {
			return v
		}
	} else if len(a.Items) > 64 {
		if v, ok := arrayViewOf[Value](a, nil); ok {
			return v
		}
	}
	n := len(a.Items)
	if n == 0 {
		return &Array[Value]{expando: a.expando, origin: a}
	}
	if n == 1 {
		var box struct {
			arr  Array[Value]
			elem [1]Value
		}
		if a.holes != nil && a.holes.has(0) {
			box.elem[0] = Undefined
			box.arr.holes = a.holes.clone()
		} else {
			box.elem[0] = a.Items[0]
		}
		box.arr.Items = box.elem[:]
		box.arr.expando = a.expando
		box.arr.origin = a
		return &box.arr
	}
	var vals []Value
	var outHoles *holeBits
	if a.holes != nil {
		vals = make([]Value, n)
		for i, x := range a.Items {
			if a.holes.has(i) {
				vals[i] = Undefined
			} else {
				vals[i] = x
			}
		}
		outHoles = a.holes.clone()
	} else {
		vals = ToValues(a.Items)
	}
	out := &Array[Value]{Items: vals, expando: a.expando, holes: outHoles}
	if n <= 64 {
		out.origin = a
	} else {
		noteArrayView(out, a)
	}
	return out
}

// FromValueArray converts a []Value array to element type T: the array it
// is a view of when there is one (viewOrigin), else a converted copy.
func FromValueArray[T any](a *Array[Value], conv func(Value) T) *Array[T] {
	if a == nil {
		return nil
	}
	a.dense()
	if o, ok := arrayViewOf[T](a, a.Items); ok {
		return o
	}
	out := make([]T, len(a.Items))
	for i, v := range a.Items {
		out[i] = conv(v)
	}
	res := &Array[T]{Items: out}
	noteArrayView(res, a)
	return res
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

// CopyWithin is Array.prototype.copyWithin(target, start, end?).
func (a *Array[T]) CopyWithin(target, start float64, end ...float64) *Array[T] {
	a.dense()
	a.holes = nil
	n := float64(len(a.Items))
	rel := func(x float64) int {
		if x != x {
			x = 0
		}
		x = math.Trunc(x)
		if x < 0 {
			x = math.Max(n+x, 0)
		}
		return int(math.Min(x, n))
	}
	to, from, fin := rel(target), rel(start), len(a.Items)
	if len(end) > 0 {
		fin = rel(end[0])
	}
	if fin > from {
		copy(a.Items[to:], a.Items[from:fin])
	}
	return a
}

// nextValue is it.next() through rt.Value (a Map or Set iterator read as a
// generator, generatorOf).
func (it *Iter[T]) nextValue() (Value, bool) {
	if it.pos >= len(it.Items) {
		return nil, false
	}
	it.pos++
	return it.Items[it.pos-1], true
}
