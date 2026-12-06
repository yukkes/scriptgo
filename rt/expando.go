package rt

import (
	"reflect"
	"runtime"
	"sync"
	"unsafe"
	"weak"
)

// Expando properties: JavaScript lets any object take properties it was not
// declared with (component.previewPending = true on a Container). A Go
// value whose type has no such field keeps them here, by its pointer, until
// it is collected.
var expandos sync.Map // uintptr -> *expando

// An expando entry remembers its object weakly: the address of a collected
// object can be reused by a new one before the cleanup removes the entry,
// and the new object must not see (or lose) the old one's properties.
type expando struct {
	owner weak.Pointer[byte]
	props *Object
}

func expandoKey(v Value) (uintptr, bool) {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Type().Elem().Size() == 0 {
		return 0, false
	}
	return rv.Pointer(), true
}

// expandoLoad is the property bag of the object at k, if it has one.
func expandoLoad(k uintptr) (*Object, bool) {
	e, ok := expandos.Load(k)
	if !ok {
		return nil, false
	}
	x := e.(*expando)
	if uintptr(unsafe.Pointer(x.owner.Value())) != k {
		return nil, false // a collected object's entry
	}
	return x.props, true
}

// expandoStore gives the object v (at k) the property bag props, unless it
// has one already; it returns the bag v has.
func expandoStore(v Value, k uintptr, props *Object) *Object {
	if o, ok := expandoLoad(k); ok {
		return o
	}
	ptr := (*byte)(reflect.ValueOf(v).UnsafePointer())
	x := &expando{owner: weak.Make(ptr), props: props}
	expandos.Store(k, x)
	// Drop the entry when v is collected (unless a new object at the
	// address has replaced it by then).
	runtime.AddCleanup(ptr, func(k uintptr) {
		if e, ok := expandos.Load(k); ok && e.(*expando) == x {
			expandos.CompareAndDelete(k, e)
		}
	}, k)
	return props
}

// expandoGet is the added property name of v.
func expandoGet(v Value, name string) (Value, bool) {
	k, ok := expandoKey(v)
	if !ok {
		return nil, false
	}
	obj, ok := expandoLoad(k)
	if !ok || !obj.Has(name) {
		return nil, false
	}
	return obj.Get(name), true
}

// expandoSet adds or replaces the property name of v; false when v cannot
// hold one (not a pointer).
func expandoSet(v Value, name string, value Value) bool {
	k, ok := expandoKey(v)
	if !ok {
		return false
	}
	o, ok := expandoLoad(k)
	if !ok {
		o = expandoStore(v, k, NewObject())
	}
	o.Put(name, value)
	return true
}

// expandoShare gives to the added properties of from (the same property
// bag, so a write through either is seen by both): to is a converted copy
// of from, as an array viewed with another element type.
func expandoShare(from, to Value) {
	fk, ok := expandoKey(from)
	if !ok {
		return
	}
	o, ok := expandoLoad(fk)
	if !ok {
		return
	}
	if tk, ok := expandoKey(to); ok {
		expandoStore(to, tk, o)
	}
}

// expandoAdopt gives the original array of a view (array views) the
// properties added to the view: the two are one array in JavaScript.
func expandoAdopt(view, origin Value) {
	vk, ok := expandoKey(view)
	if !ok {
		return
	}
	props, ok := expandoLoad(vk)
	if !ok {
		return
	}
	originKey, ok := expandoKey(origin)
	if !ok {
		return
	}
	if have := expandoStore(origin, originKey, props); have != props {
		for _, k := range props.Keys().Items {
			have.Put(k, props.Get(k))
		}
	}
}

// expandoKeys are the names of the properties added to v, in order.
func expandoKeys(v Value) []string {
	k, ok := expandoKey(v)
	if !ok {
		return nil
	}
	o, ok := expandoLoad(k)
	if !ok {
		return nil
	}
	return o.Keys().Items
}
