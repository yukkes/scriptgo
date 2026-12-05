package rt

import (
	"reflect"
	"runtime"
	"sync"
)

// Expando properties: JavaScript lets any object take properties it was not
// declared with (component.previewPending = true on a Container). A Go
// value whose type has no such field keeps them here, by its pointer, until
// it is collected.
var expandos sync.Map // uintptr -> *Object

func expandoKey(v Value) (uintptr, bool) {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return 0, false
	}
	return rv.Pointer(), true
}

// expandoGet is the added property name of v.
func expandoGet(v Value, name string) (Value, bool) {
	k, ok := expandoKey(v)
	if !ok {
		return nil, false
	}
	o, ok := expandos.Load(k)
	if !ok {
		return nil, false
	}
	obj := o.(*Object)
	if !obj.Has(name) {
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
	o, loaded := expandos.LoadOrStore(k, NewObject())
	if !loaded {
		addCleanup(v, k)
	}
	o.(*Object).Put(name, value)
	return true
}

// addCleanup drops v's properties when v is collected.
func addCleanup(v Value, k uintptr) {
	rv := reflect.ValueOf(v)
	ptr := rv.UnsafePointer()
	runtime.AddCleanup((*byte)(ptr), func(k uintptr) { expandos.Delete(k) }, k)
}

// expandoShare gives to the added properties of from (the same property
// bag, so a write through either is seen by both): to is a converted copy
// of from, as an array viewed with another element type.
func expandoShare(from, to Value) {
	fk, ok := expandoKey(from)
	if !ok {
		return
	}
	o, ok := expandos.Load(fk)
	if !ok {
		return
	}
	if tk, ok := expandoKey(to); ok {
		if _, loaded := expandos.LoadOrStore(tk, o); !loaded {
			addCleanup(to, tk)
		}
	}
}

// expandoKeys are the names of the properties added to v, in order.
func expandoKeys(v Value) []string {
	k, ok := expandoKey(v)
	if !ok {
		return nil
	}
	o, ok := expandos.Load(k)
	if !ok {
		return nil
	}
	return o.(*Object).Keys().Items
}
