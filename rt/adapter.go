package rt

// Must unwraps a Go (T, error) return value for a binding adapter, throwing
// a JavaScript Error when err is non-nil.
func Must[T any](v T, err error) T {
	if err != nil {
		Throw(NewError(err.Error()))
	}
	return v
}

// Must0 converts a Go error into a JavaScript Error throw when non-nil.
func Must0(err error) {
	if err != nil {
		Throw(NewError(err.Error()))
	}
}

// FromSlice wraps a Go slice into a JavaScript *Array[T] without copying.
func FromSlice[T any](items []T) *Array[T] {
	if items == nil {
		items = []T{}
	}
	return &Array[T]{Items: items}
}

// ToSlice returns the underlying Go slice of a *Array[T] without copying.
func ToSlice[T any](a *Array[T]) []T {
	if a == nil {
		return nil
	}
	return a.Items
}
