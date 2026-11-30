package rt

import (
	"reflect"
	"unsafe"
)

// funcIdentity returns the closure object behind a function value held in an
// interface. Go func values are not comparable, but each closure instance (or
// static function) has a distinct funcval, which the interface data word
// points at; that pointer is JavaScript function identity.
func funcIdentity(v Value) (unsafe.Pointer, bool) {
	if v == nil || reflect.TypeOf(v).Kind() != reflect.Func {
		return nil, false
	}
	return (*[2]unsafe.Pointer)(unsafe.Pointer(&v))[1], true
}

// SameFunc reports whether a and b are the same JavaScript function.
func SameFunc(a, b Value) bool {
	pa, oka := funcIdentity(a)
	pb, okb := funcIdentity(b)
	return oka && okb && pa == pb
}

// isFuncValue reports whether v holds a Go func.
func isFuncValue(v Value) bool {
	return v != nil && reflect.TypeOf(v).Kind() == reflect.Func
}
