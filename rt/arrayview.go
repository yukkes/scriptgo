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

// arrayViewOf is the *Array[T] that src is a view of, when it still holds
// the same elements as src (vals: src's elements as values, nil to read
// them from src). A view is never handed out again for its original: two
// holders would share one copy, and one's writes would show in the other's
// but not in the original.
func arrayViewOf[T any](src Value, vals []Value) (*Array[T], bool) {
	o, ok := viewOriginOf(src).(*Array[T])
	if !ok || o == nil {
		return nil, false
	}
	if !sameElements(o, src, vals) {
		return nil, false
	}
	return o, true
}

// viewOriginOf is the array view was converted from, or nil.
func viewOriginOf(view Value) Value {
	v := &arrayViews
	v.Lock()
	defer v.Unlock()
	if v.byView == nil {
		return nil
	}
	return v.byView[view]
}

// sameElements reports whether array a holds the elements of src (vals,
// or read from src when nil).
func sameElements(a, src Value, vals []Value) bool {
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
	if isNilPointer(a) || isNilPointer(b) || a == nil || b == nil {
		return isNilPointer(a) && isNilPointer(b)
	}
	oa, ob := viewOriginOf(a), viewOriginOf(b)
	if oa == nil && ob == nil {
		return false
	}
	ra, rb := a, b
	if oa != nil {
		ra = oa
	}
	if ob != nil {
		rb = ob
	}
	if ra != rb {
		return false
	}
	return (oa == nil || sameElements(a, oa, nil)) && (ob == nil || sameElements(b, ob, nil))
}
