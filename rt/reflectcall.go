package rt

import (
	"reflect"
)

var (
	valueType = reflect.TypeOf((*Value)(nil)).Elem()
	voidType  = reflect.TypeOf(Void{})
)

// optLike is implemented by every Opt[T].
type optLike interface{ OptValue() Value }

// convertTo converts a dynamic value into a reflect.Value of type t, applying
// JavaScript conversions for primitives and unwrapping/wrapping Opt values.
func convertTo(v Value, t reflect.Type) reflect.Value {
	if o, ok := v.(optLike); ok && !(reflect.TypeOf(v) == t) {
		v = o.OptValue()
	}
	if t == valueType {
		if v == nil {
			return reflect.ValueOf(&v).Elem()
		}
		rv := reflect.New(valueType).Elem()
		rv.Set(reflect.ValueOf(v))
		return rv
	}
	switch t.Kind() {
	case reflect.String:
		return reflect.ValueOf(ToString(v)).Convert(t)
	case reflect.Float64:
		if IsUndefined(v) {
			return reflect.Zero(t)
		}
		return reflect.ValueOf(ToNumber(v)).Convert(t)
	case reflect.Bool:
		return reflect.ValueOf(Truthy(v)).Convert(t)
	}
	if v == nil || IsNullish(v) {
		return reflect.Zero(t)
	}
	rv := reflect.ValueOf(v)
	if rv.Type().AssignableTo(t) {
		out := reflect.New(t).Elem()
		out.Set(rv)
		return out
	}
	// Opt[T] parameter from a present value.
	if t.Kind() == reflect.Struct && t.NumField() == 2 && t.Field(0).Name == "V" && t.Field(1).Name == "Ok" {
		out := reflect.New(t).Elem()
		out.Field(0).Set(convertTo(v, t.Field(0).Type))
		out.Field(1).SetBool(true)
		return out
	}
	// A function of another Go signature: adapt it.
	if t.Kind() == reflect.Func && rv.Kind() == reflect.Func {
		return adaptFuncValue(rv, t)
	}
	if rv.Type().ConvertibleTo(t) {
		return rv.Convert(t)
	}
	if out, ok := convertShape(v, t); ok {
		return out
	}
	if out, ok := convertPromise(v, t); ok {
		return out
	}
	return reflect.Zero(t)
}

// convertPromise re-types a promise (*Promise[A] to *Promise[B]): the new
// promise settles like the old one, its value converted.
func convertPromise(v Value, t reflect.Type) (reflect.Value, bool) {
	src, ok := v.(interface {
		promiseAny
		settledReader
	})
	if !ok || t.Kind() != reflect.Pointer {
		return reflect.Value{}, false
	}
	nv := reflect.New(t.Elem())
	resolve := nv.MethodByName("Resolve")
	reject := nv.MethodByName("Reject")
	if !resolve.IsValid() || !reject.IsValid() {
		return reflect.Value{}, false
	}
	src.onSettledAny(func() {
		val, reason, fulfilled := src.settledOutcome()
		if fulfilled {
			resolve.Call([]reflect.Value{convertTo(val, resolve.Type().In(0))})
		} else {
			reject.Call([]reflect.Value{convertTo(reason, reject.Type().In(0))})
		}
	})
	return nv, true
}

type fieldLister interface {
	InspectFields() (string, []string, []Value)
}

type fieldSetter interface {
	SetField(string, Value) bool
}

// convertShape copies an object of one generated shape into another (*T with
// SetField) property by property, as structural typing allows in TS.
func convertShape(v Value, t reflect.Type) (reflect.Value, bool) {
	if t.Kind() != reflect.Pointer || t.Elem().Kind() != reflect.Struct {
		return reflect.Value{}, false
	}
	nv := reflect.New(t.Elem())
	setter, ok := nv.Interface().(fieldSetter)
	if !ok {
		return reflect.Value{}, false
	}
	switch src := v.(type) {
	case fieldLister:
		_, ks, vs := src.InspectFields()
		for i := range ks {
			setter.SetField(ks[i], vs[i])
		}
	case *Object:
		for _, k := range src.keys {
			setter.SetField(k, src.Get(k))
		}
	default:
		return reflect.Value{}, false
	}
	return nv, true
}

// fromReflect converts call results back into a dynamic Value.
func fromReflect(outs []reflect.Value) Value {
	if len(outs) == 0 {
		return Undefined
	}
	r := outs[0]
	if r.Type() == voidType {
		return Undefined
	}
	if (r.Kind() == reflect.Pointer || r.Kind() == reflect.Interface || r.Kind() == reflect.Func || r.Kind() == reflect.Map || r.Kind() == reflect.Slice) && r.IsNil() {
		return Undefined
	}
	v := r.Interface()
	if o, ok := v.(optLike); ok {
		return o.OptValue()
	}
	return v
}

// reflectCall invokes any Go func with JavaScript calling conventions:
// missing arguments are undefined (zero), extra ones are dropped, and each
// argument is converted to the parameter type.
func reflectCall(fn Value, args []Value) (Value, bool) {
	rv := reflect.ValueOf(fn)
	if !rv.IsValid() || rv.Kind() != reflect.Func {
		return nil, false
	}
	return fromReflect(rv.Call(buildArgs(rv.Type(), args))), true
}

func buildArgs(ft reflect.Type, args []Value) []reflect.Value {
	n := ft.NumIn()
	var in []reflect.Value
	for i := 0; i < n; i++ {
		pt := ft.In(i)
		if ft.IsVariadic() && i == n-1 {
			et := pt.Elem()
			for j := i; j < len(args); j++ {
				a := args[j]
				if o, ok := a.(optLike); ok && reflect.TypeOf(a) != et {
					if IsUndefined(o.OptValue()) {
						continue
					}
				}
				in = append(in, convertTo(a, et))
			}
			break
		}
		var a Value = Undefined
		if i < len(args) {
			a = args[i]
		}
		in = append(in, convertTo(a, pt))
	}
	return in
}

// adaptFuncValue wraps fn so it has signature t.
func adaptFuncValue(fn reflect.Value, t reflect.Type) reflect.Value {
	return reflect.MakeFunc(t, func(in []reflect.Value) []reflect.Value {
		args := make([]Value, 0, len(in))
		for i, a := range in {
			if t.IsVariadic() && i == len(in)-1 {
				for j := 0; j < a.Len(); j++ {
					args = append(args, a.Index(j).Interface())
				}
				continue
			}
			args = append(args, a.Interface())
		}
		res := fromReflect(fn.Call(buildArgs(fn.Type(), args)))
		outs := make([]reflect.Value, t.NumOut())
		for i := range outs {
			if i == 0 {
				outs[i] = convertTo(res, t.Out(0))
			} else {
				outs[i] = reflect.Zero(t.Out(i))
			}
		}
		return outs
	})
}

// AdaptFunc converts a Go function of any signature into F, converting each
// argument and the result with JavaScript semantics (Opt unwrapping,
// variadic spreading). Used where a library function is taken as a value of
// a TypeScript function type whose Go signature differs.
func AdaptFunc[F any](fn Value) F {
	var zero F
	t := reflect.TypeOf(zero)
	rv := reflect.ValueOf(fn)
	if !rv.IsValid() {
		return zero
	}
	if rv.Type() == t {
		return fn.(F)
	}
	return adaptFuncValue(rv, t).Interface().(F)
}
