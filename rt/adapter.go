package rt

// Must unwraps a Go (T, error) return value for a binding adapter, throwing
// a JavaScript Error when err is non-nil.
func Must[T any](v T, err error) T {
	if err != nil {
		Throw(ErrorFromGo(err))
	}
	return v
}

// Must0 converts a Go error into a JavaScript Error throw when non-nil.
func Must0(err error) {
	if err != nil {
		Throw(ErrorFromGo(err))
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
	return a.Dense()
}

// ArgAt is args[i], or undefined past the end: how a JS function sees a
// parameter its caller did not pass.
func ArgAt(args []Value, i int) Value {
	if i < len(args) {
		return args[i]
	}
	return Undefined
}

// RestOf converts args[i:] for a rest parameter of element type T.
func RestOf[T any](args []Value, i int, conv func(Value) T) []T {
	if i >= len(args) {
		return nil
	}
	out := make([]T, len(args)-i)
	for j, a := range args[i:] {
		out[j] = conv(a)
	}
	return out
}
