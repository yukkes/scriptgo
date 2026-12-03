package rt

import (
	"reflect"
	"unsafe"
	"weak"
)

// WeakRef implements JavaScript WeakRef<T>. For heap pointer targets (objects,
// arrays, classes, records, functions) it holds a Go weak.Pointer so the GC can
// reclaim the target once no strong references remain.
type WeakRef[T any] struct {
	isWeak   bool
	wp       weak.Pointer[byte]
	elemType reflect.Type
	val      T
}

func NewWeakRef[T any](target T) *WeakRef[T] {
	rv := reflect.ValueOf(target)
	if rv.IsValid() && rv.Kind() == reflect.Pointer && !rv.IsNil() && rv.Type().Elem().Size() > 0 {
		return &WeakRef[T]{
			isWeak:   true,
			wp:       weak.Make((*byte)(rv.UnsafePointer())),
			elemType: rv.Type().Elem(),
		}
	}
	return &WeakRef[T]{val: target}
}

func (w *WeakRef[T]) Deref() T {
	var zero T
	if w == nil {
		if _, ok := any(&zero).(*Value); ok {
			return any(Undefined).(T)
		}
		return zero
	}
	if w.isWeak {
		p := w.wp.Value()
		if p == nil {
			if _, ok := any(&zero).(*Value); ok {
				return any(Undefined).(T)
			}
			return zero
		}
		return reflect.NewAt(w.elemType, unsafe.Pointer(p)).Interface().(T)
	}
	return w.val
}
