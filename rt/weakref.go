package rt

// WeakRef implements JavaScript WeakRef<T>.
type WeakRef[T any] struct {
	val T
}

func NewWeakRef[T any](target T) *WeakRef[T] {
	return &WeakRef[T]{val: target}
}

func (w *WeakRef[T]) Deref() T {
	if w == nil {
		var zero T
		return zero
	}
	return w.val
}
