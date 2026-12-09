package rt

import "sync"

// Array views. Converting an array between Go element types (*Array[*Node]
// to *Array[Value] for erased generic code, and back) copies it, where
// JavaScript has one array: result === input fails, and code that tells
// "unchanged" by identity (visitNodes, sameMap) sees a change. A conversion
// therefore remembers its copy as a view of the original: converting the
// view back gives the original, and === (SameArray) takes views of one
// array as that array, while they hold its elements.
// Only recent conversions are remembered (a fixed ring): code converts back
// soon after.
var arrayViews struct {
	sync.Mutex
	ring   [1024]arrayViewPair
	next   int
	byView map[Value]Value // view -> original
}

type arrayViewPair struct{ view, origin Value }

// noteArrayView records view as a converted copy of the array origin.
func noteArrayView(view, origin Value) {
	if view == nil || origin == nil || isNilPointer(origin) {
		return
	}
	if ga, ok := view.(goArray); ok {
		if b := ga.arrayBasePtr(); b != nil && b.sparse == nil && ga.Length() <= 64 {
			b.origin = origin
			return
		}
	}
	v := &arrayViews
	v.Lock()
	defer v.Unlock()
	if v.byView == nil {
		v.byView = map[Value]Value{}
	}
	if old := v.ring[v.next]; old.view != nil {
		delete(v.byView, old.view)
	}
	v.ring[v.next] = arrayViewPair{view, origin}
	v.next = (v.next + 1) % len(v.ring)
	v.byView[view] = origin
}

// arrayViewOf is the *Array[T] that src is a view of (directly or through
// other views), when it still holds the same elements as src (vals: src's
// elements as values, nil to read them from src). A view is never handed
// out again for its original: two holders would share one copy, and one's
// writes would show in the other's but not in the original.
func arrayViewOf[T any](src Value, vals []Value) (*Array[T], bool) {
	o := viewOriginOf(src)
	if o == nil {
		return nil, false
	}
	for range 8 {
		if o == nil || !sameElements(o, src, vals) {
			return nil, false
		}
		if a, ok := o.(*Array[T]); ok && a != nil {
			expandoAdopt(src, a)
			return a, true
		}
		o = viewOriginOf(o)
	}
	return nil, false
}

// viewRoot is the array a is a view of through every view still holding
// its elements, or a.
func viewRoot(a Value) Value {
	o := viewOriginOf(a)
	if o == nil {
		return a
	}
	root := a
	for range 8 {
		if o == nil || !sameElements(o, a, nil) {
			break
		}
		root = o
		o = viewOriginOf(o)
	}
	return root
}

// viewOriginOf is the array view was converted from, or nil.
func viewOriginOf(view Value) Value {
	if ga, ok := view.(goArray); ok {
		if b := ga.arrayBasePtr(); b != nil {
			if b.origin != nil {
				return b.origin
			}
			// Small arrays always store origin directly; only large arrays use the ring.
			if b.sparse == nil && ga.Length() <= 64 {
				return nil
			}
		}
	}
	v := &arrayViews
	v.Lock()
	defer v.Unlock()
	if v.byView == nil {
		return nil
	}
	return v.byView[view]
}

// sameElements reports whether array a holds the elements of src (vals,
// or read from src when nil). Uses goArray directly when available to avoid
// allocating temporary []Value slices.
func sameElements(a, src Value, vals []Value) bool {
	if ga, ok := a.(goArray); ok && !isNilPointer(a) {
		ga.ensureDense()
		na := int(ga.Length())
		if vals != nil {
			if na != len(vals) {
				return false
			}
			for i := 0; i < na; i++ {
				if !StrictEquals(ga.atValueInt(i), vals[i]) {
					return false
				}
			}
			return true
		}
		if gb, ok := src.(goArray); ok && !isNilPointer(src) {
			gb.ensureDense()
			if na != int(gb.Length()) {
				return false
			}
			for i := 0; i < na; i++ {
				if !StrictEquals(ga.atValueInt(i), gb.atValueInt(i)) {
					return false
				}
			}
			return true
		}
	}
	if vals == nil {
		var ok bool
		if vals, ok = asArrayValues(src); !ok {
			return false
		}
	}
	avals, ok := asArrayValues(a)
	if !ok || len(avals) != len(vals) {
		return false
	}
	for i, x := range avals {
		if !StrictEquals(x, vals[i]) {
			return false
		}
	}
	return true
}

// SameArray is === for arrays: the same array, or copies made by
// conversions of one array (views) that still hold its elements.
func SameArray(a, b Value) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil || isNilPointer(a) || isNilPointer(b) {
		return (a == nil || isNilPointer(a)) && (b == nil || isNilPointer(b))
	}
	return viewRoot(a) == viewRoot(b)
}
