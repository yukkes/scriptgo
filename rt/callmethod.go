package rt

import "reflect"

// Typed dynamic method call helpers. When a method is called on a dynamically
// typed value (e.g. a TypeScript interface with methods, represented as *Object
// holding typed Go closures), CallMethodN checks for the exact Go function type
// on *Object and calls it directly without boxing arguments or going through
// reflect.Value.Call. On any miss (non-*Object receiver, prototype method,
// ThisFunc, different arity/signature, or missing property), it falls back to
// CallMethod and converts the result to R.

//go:noinline
func callArg(a Value) Value {
	if o, ok := a.(optValuer); ok {
		return o.OptValue()
	}
	if f, ok := a.(float64); ok {
		return BoxNum(f)
	}
	return a
}

func fromCallResult[R any](v Value) R {
	if r, ok := v.(R); ok {
		return r
	}
	return fromCallResultSlow[R](v)
}

//go:noinline
func fromCallResultSlow[R any](v Value) R {
	var zero R
	t := reflect.TypeOf((*R)(nil)).Elem()
	rv := toReflect(v, t)
	if !rv.IsValid() {
		return zero
	}
	if r, ok := rv.Interface().(R); ok {
		return r
	}
	return zero
}

func CallMethod0[R any](v Value, name string) R {
	if o, ok := v.(*Object); ok && o != nil {
		if fn, ok := o.Get(name).(func() R); ok && fn != nil {
			pendingThis = v
			r := fn()
			pendingThis = nil
			return r
		}
	}
	return fromCallResult[R](CallMethod(v, name))
}

func CallMethod1[A1, R any](v Value, name string, nArgs int, a1 A1) R {
	if o, ok := v.(*Object); ok && o != nil {
		if fn, ok := o.Get(name).(func(A1) R); ok && fn != nil {
			pendingThis = v
			r := fn(a1)
			pendingThis = nil
			return r
		}
	}
	return callMethodFallback1[A1, R](v, name, nArgs, a1)
}

//go:noinline
func callMethodFallback1[A1, R any](v Value, name string, nArgs int, a1 A1) R {
	if nArgs == 0 {
		return fromCallResult[R](CallMethod(v, name))
	}
	return fromCallResult[R](CallMethod(v, name, callArg(a1)))
}

func CallMethod2[A1, A2, R any](v Value, name string, nArgs int, a1 A1, a2 A2) R {
	if o, ok := v.(*Object); ok && o != nil {
		if fn, ok := o.Get(name).(func(A1, A2) R); ok && fn != nil {
			pendingThis = v
			r := fn(a1, a2)
			pendingThis = nil
			return r
		}
	}
	return callMethodFallback2[A1, A2, R](v, name, nArgs, a1, a2)
}

//go:noinline
func callMethodFallback2[A1, A2, R any](v Value, name string, nArgs int, a1 A1, a2 A2) R {
	var buf [2]Value
	if nArgs >= 1 {
		buf[0] = callArg(a1)
	}
	if nArgs >= 2 {
		buf[1] = callArg(a2)
	}
	return fromCallResult[R](CallMethod(v, name, buf[:nArgs]...))
}

func CallMethod3[A1, A2, A3, R any](v Value, name string, nArgs int, a1 A1, a2 A2, a3 A3) R {
	if o, ok := v.(*Object); ok && o != nil {
		if fn, ok := o.Get(name).(func(A1, A2, A3) R); ok && fn != nil {
			pendingThis = v
			r := fn(a1, a2, a3)
			pendingThis = nil
			return r
		}
	}
	return callMethodFallback3[A1, A2, A3, R](v, name, nArgs, a1, a2, a3)
}

//go:noinline
func callMethodFallback3[A1, A2, A3, R any](v Value, name string, nArgs int, a1 A1, a2 A2, a3 A3) R {
	var buf [3]Value
	if nArgs >= 1 {
		buf[0] = callArg(a1)
	}
	if nArgs >= 2 {
		buf[1] = callArg(a2)
	}
	if nArgs >= 3 {
		buf[2] = callArg(a3)
	}
	return fromCallResult[R](CallMethod(v, name, buf[:nArgs]...))
}

func CallMethod4[A1, A2, A3, A4, R any](v Value, name string, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4) R {
	if o, ok := v.(*Object); ok && o != nil {
		if fn, ok := o.Get(name).(func(A1, A2, A3, A4) R); ok && fn != nil {
			pendingThis = v
			r := fn(a1, a2, a3, a4)
			pendingThis = nil
			return r
		}
	}
	return callMethodFallback4[A1, A2, A3, A4, R](v, name, nArgs, a1, a2, a3, a4)
}

//go:noinline
func callMethodFallback4[A1, A2, A3, A4, R any](v Value, name string, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4) R {
	var buf [4]Value
	if nArgs >= 1 {
		buf[0] = callArg(a1)
	}
	if nArgs >= 2 {
		buf[1] = callArg(a2)
	}
	if nArgs >= 3 {
		buf[2] = callArg(a3)
	}
	if nArgs >= 4 {
		buf[3] = callArg(a4)
	}
	return fromCallResult[R](CallMethod(v, name, buf[:nArgs]...))
}

func CallMethod5[A1, A2, A3, A4, A5, R any](v Value, name string, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4, a5 A5) R {
	if o, ok := v.(*Object); ok && o != nil {
		if fn, ok := o.Get(name).(func(A1, A2, A3, A4, A5) R); ok && fn != nil {
			pendingThis = v
			r := fn(a1, a2, a3, a4, a5)
			pendingThis = nil
			return r
		}
	}
	return callMethodFallback5[A1, A2, A3, A4, A5, R](v, name, nArgs, a1, a2, a3, a4, a5)
}

//go:noinline
func callMethodFallback5[A1, A2, A3, A4, A5, R any](v Value, name string, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4, a5 A5) R {
	var buf [5]Value
	if nArgs >= 1 {
		buf[0] = callArg(a1)
	}
	if nArgs >= 2 {
		buf[1] = callArg(a2)
	}
	if nArgs >= 3 {
		buf[2] = callArg(a3)
	}
	if nArgs >= 4 {
		buf[3] = callArg(a4)
	}
	if nArgs >= 5 {
		buf[4] = callArg(a5)
	}
	return fromCallResult[R](CallMethod(v, name, buf[:nArgs]...))
}

func CallMethod6[A1, A2, A3, A4, A5, A6, R any](v Value, name string, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4, a5 A5, a6 A6) R {
	if o, ok := v.(*Object); ok && o != nil {
		if fn, ok := o.Get(name).(func(A1, A2, A3, A4, A5, A6) R); ok && fn != nil {
			pendingThis = v
			r := fn(a1, a2, a3, a4, a5, a6)
			pendingThis = nil
			return r
		}
	}
	return callMethodFallback6[A1, A2, A3, A4, A5, A6, R](v, name, nArgs, a1, a2, a3, a4, a5, a6)
}

//go:noinline
func callMethodFallback6[A1, A2, A3, A4, A5, A6, R any](v Value, name string, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4, a5 A5, a6 A6) R {
	var buf [6]Value
	if nArgs >= 1 {
		buf[0] = callArg(a1)
	}
	if nArgs >= 2 {
		buf[1] = callArg(a2)
	}
	if nArgs >= 3 {
		buf[2] = callArg(a3)
	}
	if nArgs >= 4 {
		buf[3] = callArg(a4)
	}
	if nArgs >= 5 {
		buf[4] = callArg(a5)
	}
	if nArgs >= 6 {
		buf[5] = callArg(a6)
	}
	return fromCallResult[R](CallMethod(v, name, buf[:nArgs]...))
}

func CallMethod7[A1, A2, A3, A4, A5, A6, A7, R any](v Value, name string, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4, a5 A5, a6 A6, a7 A7) R {
	if o, ok := v.(*Object); ok && o != nil {
		if fn, ok := o.Get(name).(func(A1, A2, A3, A4, A5, A6, A7) R); ok && fn != nil {
			pendingThis = v
			r := fn(a1, a2, a3, a4, a5, a6, a7)
			pendingThis = nil
			return r
		}
	}
	return callMethodFallback7[A1, A2, A3, A4, A5, A6, A7, R](v, name, nArgs, a1, a2, a3, a4, a5, a6, a7)
}

//go:noinline
func callMethodFallback7[A1, A2, A3, A4, A5, A6, A7, R any](v Value, name string, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4, a5 A5, a6 A6, a7 A7) R {
	var buf [7]Value
	if nArgs >= 1 {
		buf[0] = callArg(a1)
	}
	if nArgs >= 2 {
		buf[1] = callArg(a2)
	}
	if nArgs >= 3 {
		buf[2] = callArg(a3)
	}
	if nArgs >= 4 {
		buf[3] = callArg(a4)
	}
	if nArgs >= 5 {
		buf[4] = callArg(a5)
	}
	if nArgs >= 6 {
		buf[5] = callArg(a6)
	}
	if nArgs >= 7 {
		buf[6] = callArg(a7)
	}
	return fromCallResult[R](CallMethod(v, name, buf[:nArgs]...))
}

func CallMethodVoid0(v Value, name string) {
	if o, ok := v.(*Object); ok && o != nil {
		if fn, ok := o.Get(name).(func()); ok && fn != nil {
			pendingThis = v
			fn()
			pendingThis = nil
			return
		}
	}
	CallMethod(v, name)
}

func CallMethodVoid1[A1 any](v Value, name string, nArgs int, a1 A1) {
	if o, ok := v.(*Object); ok && o != nil {
		if fn, ok := o.Get(name).(func(A1)); ok && fn != nil {
			pendingThis = v
			fn(a1)
			pendingThis = nil
			return
		}
	}
	callMethodVoidFallback1(v, name, nArgs, a1)
}

//go:noinline
func callMethodVoidFallback1[A1 any](v Value, name string, nArgs int, a1 A1) {
	if nArgs == 0 {
		CallMethod(v, name)
		return
	}
	CallMethod(v, name, callArg(a1))
}

func CallMethodVoid2[A1, A2 any](v Value, name string, nArgs int, a1 A1, a2 A2) {
	if o, ok := v.(*Object); ok && o != nil {
		if fn, ok := o.Get(name).(func(A1, A2)); ok && fn != nil {
			pendingThis = v
			fn(a1, a2)
			pendingThis = nil
			return
		}
	}
	callMethodVoidFallback2(v, name, nArgs, a1, a2)
}

//go:noinline
func callMethodVoidFallback2[A1, A2 any](v Value, name string, nArgs int, a1 A1, a2 A2) {
	var buf [2]Value
	if nArgs >= 1 {
		buf[0] = callArg(a1)
	}
	if nArgs >= 2 {
		buf[1] = callArg(a2)
	}
	CallMethod(v, name, buf[:nArgs]...)
}

func CallMethodVoid3[A1, A2, A3 any](v Value, name string, nArgs int, a1 A1, a2 A2, a3 A3) {
	if o, ok := v.(*Object); ok && o != nil {
		if fn, ok := o.Get(name).(func(A1, A2, A3)); ok && fn != nil {
			pendingThis = v
			fn(a1, a2, a3)
			pendingThis = nil
			return
		}
	}
	callMethodVoidFallback3(v, name, nArgs, a1, a2, a3)
}

//go:noinline
func callMethodVoidFallback3[A1, A2, A3 any](v Value, name string, nArgs int, a1 A1, a2 A2, a3 A3) {
	var buf [3]Value
	if nArgs >= 1 {
		buf[0] = callArg(a1)
	}
	if nArgs >= 2 {
		buf[1] = callArg(a2)
	}
	if nArgs >= 3 {
		buf[2] = callArg(a3)
	}
	CallMethod(v, name, buf[:nArgs]...)
}

func CallMethodVoid4[A1, A2, A3, A4 any](v Value, name string, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4) {
	if o, ok := v.(*Object); ok && o != nil {
		if fn, ok := o.Get(name).(func(A1, A2, A3, A4)); ok && fn != nil {
			pendingThis = v
			fn(a1, a2, a3, a4)
			pendingThis = nil
			return
		}
	}
	callMethodVoidFallback4(v, name, nArgs, a1, a2, a3, a4)
}

//go:noinline
func callMethodVoidFallback4[A1, A2, A3, A4 any](v Value, name string, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4) {
	var buf [4]Value
	if nArgs >= 1 {
		buf[0] = callArg(a1)
	}
	if nArgs >= 2 {
		buf[1] = callArg(a2)
	}
	if nArgs >= 3 {
		buf[2] = callArg(a3)
	}
	if nArgs >= 4 {
		buf[3] = callArg(a4)
	}
	CallMethod(v, name, buf[:nArgs]...)
}

func CallMethodVoid5[A1, A2, A3, A4, A5 any](v Value, name string, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4, a5 A5) {
	if o, ok := v.(*Object); ok && o != nil {
		if fn, ok := o.Get(name).(func(A1, A2, A3, A4, A5)); ok && fn != nil {
			pendingThis = v
			fn(a1, a2, a3, a4, a5)
			pendingThis = nil
			return
		}
	}
	callMethodVoidFallback5(v, name, nArgs, a1, a2, a3, a4, a5)
}

//go:noinline
func callMethodVoidFallback5[A1, A2, A3, A4, A5 any](v Value, name string, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4, a5 A5) {
	var buf [5]Value
	if nArgs >= 1 {
		buf[0] = callArg(a1)
	}
	if nArgs >= 2 {
		buf[1] = callArg(a2)
	}
	if nArgs >= 3 {
		buf[2] = callArg(a3)
	}
	if nArgs >= 4 {
		buf[3] = callArg(a4)
	}
	if nArgs >= 5 {
		buf[4] = callArg(a5)
	}
	CallMethod(v, name, buf[:nArgs]...)
}

func CallMethodVoid6[A1, A2, A3, A4, A5, A6 any](v Value, name string, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4, a5 A5, a6 A6) {
	if o, ok := v.(*Object); ok && o != nil {
		if fn, ok := o.Get(name).(func(A1, A2, A3, A4, A5, A6)); ok && fn != nil {
			pendingThis = v
			fn(a1, a2, a3, a4, a5, a6)
			pendingThis = nil
			return
		}
	}
	callMethodVoidFallback6(v, name, nArgs, a1, a2, a3, a4, a5, a6)
}

//go:noinline
func callMethodVoidFallback6[A1, A2, A3, A4, A5, A6 any](v Value, name string, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4, a5 A5, a6 A6) {
	var buf [6]Value
	if nArgs >= 1 {
		buf[0] = callArg(a1)
	}
	if nArgs >= 2 {
		buf[1] = callArg(a2)
	}
	if nArgs >= 3 {
		buf[2] = callArg(a3)
	}
	if nArgs >= 4 {
		buf[3] = callArg(a4)
	}
	if nArgs >= 5 {
		buf[4] = callArg(a5)
	}
	if nArgs >= 6 {
		buf[5] = callArg(a6)
	}
	CallMethod(v, name, buf[:nArgs]...)
}

func CallMethodVoid7[A1, A2, A3, A4, A5, A6, A7 any](v Value, name string, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4, a5 A5, a6 A6, a7 A7) {
	if o, ok := v.(*Object); ok && o != nil {
		if fn, ok := o.Get(name).(func(A1, A2, A3, A4, A5, A6, A7)); ok && fn != nil {
			pendingThis = v
			fn(a1, a2, a3, a4, a5, a6, a7)
			pendingThis = nil
			return
		}
	}
	callMethodVoidFallback7(v, name, nArgs, a1, a2, a3, a4, a5, a6, a7)
}

//go:noinline
func callMethodVoidFallback7[A1, A2, A3, A4, A5, A6, A7 any](v Value, name string, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4, a5 A5, a6 A6, a7 A7) {
	var buf [7]Value
	if nArgs >= 1 {
		buf[0] = callArg(a1)
	}
	if nArgs >= 2 {
		buf[1] = callArg(a2)
	}
	if nArgs >= 3 {
		buf[2] = callArg(a3)
	}
	if nArgs >= 4 {
		buf[3] = callArg(a4)
	}
	if nArgs >= 5 {
		buf[4] = callArg(a5)
	}
	if nArgs >= 6 {
		buf[5] = callArg(a6)
	}
	if nArgs >= 7 {
		buf[6] = callArg(a7)
	}
	CallMethod(v, name, buf[:nArgs]...)
}

// Typed dynamic function call helpers. When a dynamic function value is cast
// and immediately invoked (e.g. from a dispatch table or optional property),
// CallFuncN checks for the exact Go function signature directly without
// allocating a reflect.MakeFunc wrapper. On any miss, it falls back to a
// single CallDynamic invocation.

func CallFunc0[R any](fn Value) R {
	if f, ok := fn.(func() R); ok && f != nil {
		return f()
	}
	return fromCallResult[R](CallDynamic(fn))
}

func CallFunc1[A1, R any](fn Value, nArgs int, a1 A1) R {
	if f, ok := fn.(func(A1) R); ok && f != nil {
		return f(a1)
	}
	return callFuncFallback1[A1, R](fn, nArgs, a1)
}

//go:noinline
func callFuncFallback1[A1, R any](fn Value, nArgs int, a1 A1) R {
	if nArgs == 0 {
		return fromCallResult[R](CallDynamic(fn))
	}
	return fromCallResult[R](CallDynamic(fn, callArg(a1)))
}

func CallFunc2[A1, A2, R any](fn Value, nArgs int, a1 A1, a2 A2) R {
	if f, ok := fn.(func(A1, A2) R); ok && f != nil {
		return f(a1, a2)
	}
	return callFuncFallback2[A1, A2, R](fn, nArgs, a1, a2)
}

//go:noinline
func callFuncFallback2[A1, A2, R any](fn Value, nArgs int, a1 A1, a2 A2) R {
	var buf [2]Value
	if nArgs >= 1 {
		buf[0] = callArg(a1)
	}
	if nArgs >= 2 {
		buf[1] = callArg(a2)
	}
	return fromCallResult[R](CallDynamic(fn, buf[:nArgs]...))
}

func CallFunc3[A1, A2, A3, R any](fn Value, nArgs int, a1 A1, a2 A2, a3 A3) R {
	if f, ok := fn.(func(A1, A2, A3) R); ok && f != nil {
		return f(a1, a2, a3)
	}
	return callFuncFallback3[A1, A2, A3, R](fn, nArgs, a1, a2, a3)
}

//go:noinline
func callFuncFallback3[A1, A2, A3, R any](fn Value, nArgs int, a1 A1, a2 A2, a3 A3) R {
	var buf [3]Value
	if nArgs >= 1 {
		buf[0] = callArg(a1)
	}
	if nArgs >= 2 {
		buf[1] = callArg(a2)
	}
	if nArgs >= 3 {
		buf[2] = callArg(a3)
	}
	return fromCallResult[R](CallDynamic(fn, buf[:nArgs]...))
}

func CallFunc4[A1, A2, A3, A4, R any](fn Value, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4) R {
	if f, ok := fn.(func(A1, A2, A3, A4) R); ok && f != nil {
		return f(a1, a2, a3, a4)
	}
	return callFuncFallback4[A1, A2, A3, A4, R](fn, nArgs, a1, a2, a3, a4)
}

//go:noinline
func callFuncFallback4[A1, A2, A3, A4, R any](fn Value, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4) R {
	var buf [4]Value
	if nArgs >= 1 {
		buf[0] = callArg(a1)
	}
	if nArgs >= 2 {
		buf[1] = callArg(a2)
	}
	if nArgs >= 3 {
		buf[2] = callArg(a3)
	}
	if nArgs >= 4 {
		buf[3] = callArg(a4)
	}
	return fromCallResult[R](CallDynamic(fn, buf[:nArgs]...))
}

func CallFuncVoid0(fn Value) {
	if f, ok := fn.(func()); ok && f != nil {
		f()
		return
	}
	CallDynamic(fn)
}

func CallFuncVoid1[A1 any](fn Value, nArgs int, a1 A1) {
	if f, ok := fn.(func(A1)); ok && f != nil {
		f(a1)
		return
	}
	callFuncVoidFallback1(fn, nArgs, a1)
}

//go:noinline
func callFuncVoidFallback1[A1 any](fn Value, nArgs int, a1 A1) {
	if nArgs == 0 {
		CallDynamic(fn)
		return
	}
	CallDynamic(fn, callArg(a1))
}

func CallFuncVoid2[A1, A2 any](fn Value, nArgs int, a1 A1, a2 A2) {
	if f, ok := fn.(func(A1, A2)); ok && f != nil {
		f(a1, a2)
		return
	}
	callFuncVoidFallback2(fn, nArgs, a1, a2)
}

//go:noinline
func callFuncVoidFallback2[A1, A2 any](fn Value, nArgs int, a1 A1, a2 A2) {
	var buf [2]Value
	if nArgs >= 1 {
		buf[0] = callArg(a1)
	}
	if nArgs >= 2 {
		buf[1] = callArg(a2)
	}
	CallDynamic(fn, buf[:nArgs]...)
}

func CallFuncVoid3[A1, A2, A3 any](fn Value, nArgs int, a1 A1, a2 A2, a3 A3) {
	if f, ok := fn.(func(A1, A2, A3)); ok && f != nil {
		f(a1, a2, a3)
		return
	}
	callFuncVoidFallback3(fn, nArgs, a1, a2, a3)
}

//go:noinline
func callFuncVoidFallback3[A1, A2, A3 any](fn Value, nArgs int, a1 A1, a2 A2, a3 A3) {
	var buf [3]Value
	if nArgs >= 1 {
		buf[0] = callArg(a1)
	}
	if nArgs >= 2 {
		buf[1] = callArg(a2)
	}
	if nArgs >= 3 {
		buf[2] = callArg(a3)
	}
	CallDynamic(fn, buf[:nArgs]...)
}

func CallFuncVoid4[A1, A2, A3, A4 any](fn Value, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4) {
	if f, ok := fn.(func(A1, A2, A3, A4)); ok && f != nil {
		f(a1, a2, a3, a4)
		return
	}
	callFuncVoidFallback4(fn, nArgs, a1, a2, a3, a4)
}

//go:noinline
func callFuncVoidFallback4[A1, A2, A3, A4 any](fn Value, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4) {
	var buf [4]Value
	if nArgs >= 1 {
		buf[0] = callArg(a1)
	}
	if nArgs >= 2 {
		buf[1] = callArg(a2)
	}
	if nArgs >= 3 {
		buf[2] = callArg(a3)
	}
	if nArgs >= 4 {
		buf[3] = callArg(a4)
	}
	CallDynamic(fn, buf[:nArgs]...)
}

// CallFunc5..7 and CallFuncVoid5..7: as CallFunc4, for longer signatures
// (a value of a generic function type called with its type parameters
// erased).

func CallFunc5[A1, A2, A3, A4, A5, R any](fn Value, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4, a5 A5) R {
	if f, ok := fn.(func(A1, A2, A3, A4, A5) R); ok && f != nil {
		return f(a1, a2, a3, a4, a5)
	}
	return callFuncFallback5[A1, A2, A3, A4, A5, R](fn, nArgs, a1, a2, a3, a4, a5)
}

//go:noinline
func callFuncFallback5[A1, A2, A3, A4, A5, R any](fn Value, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4, a5 A5) R {
	var buf [5]Value
	if nArgs >= 1 {
		buf[0] = callArg(a1)
	}
	if nArgs >= 2 {
		buf[1] = callArg(a2)
	}
	if nArgs >= 3 {
		buf[2] = callArg(a3)
	}
	if nArgs >= 4 {
		buf[3] = callArg(a4)
	}
	if nArgs >= 5 {
		buf[4] = callArg(a5)
	}
	return fromCallResult[R](CallDynamic(fn, buf[:nArgs]...))
}

func CallFuncVoid5[A1, A2, A3, A4, A5 any](fn Value, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4, a5 A5) {
	if f, ok := fn.(func(A1, A2, A3, A4, A5)); ok && f != nil {
		f(a1, a2, a3, a4, a5)
		return
	}
	callFuncVoidFallback5(fn, nArgs, a1, a2, a3, a4, a5)
}

//go:noinline
func callFuncVoidFallback5[A1, A2, A3, A4, A5 any](fn Value, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4, a5 A5) {
	var buf [5]Value
	if nArgs >= 1 {
		buf[0] = callArg(a1)
	}
	if nArgs >= 2 {
		buf[1] = callArg(a2)
	}
	if nArgs >= 3 {
		buf[2] = callArg(a3)
	}
	if nArgs >= 4 {
		buf[3] = callArg(a4)
	}
	if nArgs >= 5 {
		buf[4] = callArg(a5)
	}
	CallDynamic(fn, buf[:nArgs]...)
}

func CallFunc6[A1, A2, A3, A4, A5, A6, R any](fn Value, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4, a5 A5, a6 A6) R {
	if f, ok := fn.(func(A1, A2, A3, A4, A5, A6) R); ok && f != nil {
		return f(a1, a2, a3, a4, a5, a6)
	}
	return callFuncFallback6[A1, A2, A3, A4, A5, A6, R](fn, nArgs, a1, a2, a3, a4, a5, a6)
}

//go:noinline
func callFuncFallback6[A1, A2, A3, A4, A5, A6, R any](fn Value, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4, a5 A5, a6 A6) R {
	var buf [6]Value
	if nArgs >= 1 {
		buf[0] = callArg(a1)
	}
	if nArgs >= 2 {
		buf[1] = callArg(a2)
	}
	if nArgs >= 3 {
		buf[2] = callArg(a3)
	}
	if nArgs >= 4 {
		buf[3] = callArg(a4)
	}
	if nArgs >= 5 {
		buf[4] = callArg(a5)
	}
	if nArgs >= 6 {
		buf[5] = callArg(a6)
	}
	return fromCallResult[R](CallDynamic(fn, buf[:nArgs]...))
}

func CallFuncVoid6[A1, A2, A3, A4, A5, A6 any](fn Value, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4, a5 A5, a6 A6) {
	if f, ok := fn.(func(A1, A2, A3, A4, A5, A6)); ok && f != nil {
		f(a1, a2, a3, a4, a5, a6)
		return
	}
	callFuncVoidFallback6(fn, nArgs, a1, a2, a3, a4, a5, a6)
}

//go:noinline
func callFuncVoidFallback6[A1, A2, A3, A4, A5, A6 any](fn Value, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4, a5 A5, a6 A6) {
	var buf [6]Value
	if nArgs >= 1 {
		buf[0] = callArg(a1)
	}
	if nArgs >= 2 {
		buf[1] = callArg(a2)
	}
	if nArgs >= 3 {
		buf[2] = callArg(a3)
	}
	if nArgs >= 4 {
		buf[3] = callArg(a4)
	}
	if nArgs >= 5 {
		buf[4] = callArg(a5)
	}
	if nArgs >= 6 {
		buf[5] = callArg(a6)
	}
	CallDynamic(fn, buf[:nArgs]...)
}

func CallFunc7[A1, A2, A3, A4, A5, A6, A7, R any](fn Value, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4, a5 A5, a6 A6, a7 A7) R {
	if f, ok := fn.(func(A1, A2, A3, A4, A5, A6, A7) R); ok && f != nil {
		return f(a1, a2, a3, a4, a5, a6, a7)
	}
	return callFuncFallback7[A1, A2, A3, A4, A5, A6, A7, R](fn, nArgs, a1, a2, a3, a4, a5, a6, a7)
}

//go:noinline
func callFuncFallback7[A1, A2, A3, A4, A5, A6, A7, R any](fn Value, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4, a5 A5, a6 A6, a7 A7) R {
	var buf [7]Value
	if nArgs >= 1 {
		buf[0] = callArg(a1)
	}
	if nArgs >= 2 {
		buf[1] = callArg(a2)
	}
	if nArgs >= 3 {
		buf[2] = callArg(a3)
	}
	if nArgs >= 4 {
		buf[3] = callArg(a4)
	}
	if nArgs >= 5 {
		buf[4] = callArg(a5)
	}
	if nArgs >= 6 {
		buf[5] = callArg(a6)
	}
	if nArgs >= 7 {
		buf[6] = callArg(a7)
	}
	return fromCallResult[R](CallDynamic(fn, buf[:nArgs]...))
}

func CallFuncVoid7[A1, A2, A3, A4, A5, A6, A7 any](fn Value, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4, a5 A5, a6 A6, a7 A7) {
	if f, ok := fn.(func(A1, A2, A3, A4, A5, A6, A7)); ok && f != nil {
		f(a1, a2, a3, a4, a5, a6, a7)
		return
	}
	callFuncVoidFallback7(fn, nArgs, a1, a2, a3, a4, a5, a6, a7)
}

//go:noinline
func callFuncVoidFallback7[A1, A2, A3, A4, A5, A6, A7 any](fn Value, nArgs int, a1 A1, a2 A2, a3 A3, a4 A4, a5 A5, a6 A6, a7 A7) {
	var buf [7]Value
	if nArgs >= 1 {
		buf[0] = callArg(a1)
	}
	if nArgs >= 2 {
		buf[1] = callArg(a2)
	}
	if nArgs >= 3 {
		buf[2] = callArg(a3)
	}
	if nArgs >= 4 {
		buf[3] = callArg(a4)
	}
	if nArgs >= 5 {
		buf[4] = callArg(a5)
	}
	if nArgs >= 6 {
		buf[5] = callArg(a6)
	}
	if nArgs >= 7 {
		buf[6] = callArg(a7)
	}
	CallDynamic(fn, buf[:nArgs]...)
}
