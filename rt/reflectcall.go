package rt

import (
	"fmt"
	"reflect"
	"runtime/debug"
	"strings"
)

// Calling Go functions of any signature with dynamic arguments. Generated
// code calls statically typed functions directly; these helpers serve values
// that crossed into rt.Value (callbacks stored in objects, functions passed
// through `any`, bound functions). They use reflect.Value.Call and MakeFunc,
// which do not defeat the linker's dead-code elimination (only method lookup
// by name does).

var valueType = reflect.TypeOf((*Value)(nil)).Elem()

var bytesType = reflect.TypeOf((*Bytes)(nil))

// fromReflect converts a Go result back to a dynamic value.
func fromReflect(r reflect.Value) Value {
	if !r.IsValid() {
		return Undefined
	}
	if r.Kind() == reflect.Interface && r.IsNil() {
		return Undefined
	}
	v := r.Interface()
	if o, ok := v.(optValuer); ok {
		return o.OptValue()
	}
	return v
}

// toReflect converts a dynamic value to a Go value of type t, as generated
// code would at a typed boundary.
func toReflect(v Value, t reflect.Type) reflect.Value {
	if v == nil || v == Undefined || v == Null {
		if t.Kind() == reflect.Interface && valueType.AssignableTo(t) {
			if v == nil {
				v = Undefined
			}
			return reflect.ValueOf(&v).Elem().Convert(t)
		}
		return reflect.Zero(t)
	}
	rv := reflect.ValueOf(v)
	if rv.Type().AssignableTo(t) {
		return rv.Convert(t)
	}
	if c, ok := v.(ViewAs); ok {
		// A value standing in for another (a Proxy forwarding to an object).
		if r, ok := c.ViewAs(reflect.Zero(t).Interface()); ok && r != nil && reflect.TypeOf(r).AssignableTo(t) {
			return reflect.ValueOf(r).Convert(t)
		}
	}
	if f := fromDyn[t]; f != nil {
		if r := f(v); r.IsValid() {
			return r
		}
		return reflect.Zero(t)
	}
	switch t.Kind() {
	case reflect.Float64:
		return reflect.ValueOf(ToNumber(v))
	case reflect.String:
		return reflect.ValueOf(ToString(v))
	case reflect.Bool:
		return reflect.ValueOf(Truthy(v))
	case reflect.Func:
		if _, ok := v.(Callable); (rv.Kind() == reflect.Func && !rv.IsNil()) || ok {
			return adaptFunc(v, t)
		}
	case reflect.Pointer:
		if str, ok := v.(string); ok && t == bytesType {
			// A stream with an encoding delivers strings to a Buffer listener.
			return reflect.ValueOf(BufferFrom(str))
		}
		if r, ok := adoptPromiseReflect(v, t); ok {
			return r
		}
		if r, ok := viewCollection(v, t); ok {
			return r
		}
		if r, ok := adoptArrayReflect(v, t); ok {
			// An array of other elements: each converted.
			return r
		}
		if strings.HasPrefix(t.Elem().Name(), "Record[") {
			return recordFromDynReflect(v, t)
		}
		if _, ok := reflect.Zero(t).Interface().(Ordered); ok {
			return structFromDynReflect(v, t)
		}
		if r, ok := reshape(v, t); ok {
			return r
		}
		if traceThrows {
			ErrorLog(fmt.Sprintf("scriptgo: toReflect %v of %T\n%s", t, v, debug.Stack()))
		}
	case reflect.Struct:
		// rt.Opt[T]: { V T; Ok bool }
		if strings.HasPrefix(t.Name(), "Opt[") {
			out := reflect.New(t).Elem()
			out.Field(0).Set(toReflect(v, t.Field(0).Type))
			out.Field(1).SetBool(true)
			return out
		}
	}
	return reflect.Zero(t)
}

// adaptFunc wraps a function value as a Go function of type t.
func adaptFunc(fn Value, t reflect.Type) reflect.Value {
	return reflect.MakeFunc(t, func(in []reflect.Value) []reflect.Value {
		var args []Value
		for i, a := range in {
			if t.IsVariadic() && i == len(in)-1 {
				for j := 0; j < a.Len(); j++ {
					args = append(args, fromReflect(a.Index(j)))
				}
				continue
			}
			args = append(args, fromReflect(a))
		}
		res := CallDynamic(fn, args...)
		if t.NumOut() == 0 {
			return nil
		}
		return []reflect.Value{toReflect(res, t.Out(0))}
	})
}

// callReflect calls any Go function value with dynamic arguments.
func callReflect(fn Value, args []Value) (Value, bool) {
	rv := reflect.ValueOf(fn)
	if rv.Kind() != reflect.Func || rv.IsNil() {
		return nil, false
	}
	t := rv.Type()
	n := t.NumIn()
	var in []reflect.Value
	if t.IsVariadic() {
		capN := n - 1
		if len(args) > capN {
			capN = len(args)
		}
		if capN > 0 {
			in = make([]reflect.Value, 0, capN)
		}
		for i := 0; i < n; i++ {
			if i == n-1 {
				el := t.In(i).Elem()
				for j := i; j < len(args); j++ {
					in = append(in, toReflect(args[j], el))
				}
				break
			}
			var a Value = Undefined
			if i < len(args) {
				a = args[i]
			}
			in = append(in, toReflect(a, t.In(i)))
		}
	} else if n > 0 {
		in = make([]reflect.Value, n)
		for i := 0; i < n; i++ {
			var a Value = Undefined
			if i < len(args) {
				a = args[i]
			}
			in[i] = toReflect(a, t.In(i))
		}
	}
	out := rv.Call(in)
	if len(out) == 0 {
		return Undefined, true
	}
	return fromReflect(out[0]), true
}

// funcMethod implements bind, call and apply on a function value.
func funcMethod(fn Value, name string, args []Value) (Value, bool) {
	if reflect.ValueOf(fn).Kind() != reflect.Func {
		return nil, false
	}
	if f, ok := fn.(ThisFunc); ok {
		var this Value = Undefined
		if len(args) > 0 {
			this = args[0]
		}
		switch name {
		case "call":
			if len(args) > 0 {
				args = args[1:]
			}
			return f(this, args...), true
		case "apply":
			if len(args) > 1 {
				return f(this, IterValues(args[1])...), true
			}
			return f(this), true
		case "bind":
			var bound []Value
			if len(args) > 1 {
				bound = append(bound, args[1:]...)
			}
			return func(more ...Value) Value {
				return f(this, append(append([]Value(nil), bound...), more...)...)
			}, true
		}
	}
	switch name {
	case "bind":
		var bound []Value
		if len(args) > 1 {
			bound = append(bound, args[1:]...)
		}
		return func(more ...Value) Value {
			return CallDynamic(fn, append(append([]Value(nil), bound...), more...)...)
		}, true
	case "call":
		if len(args) > 0 {
			args = args[1:]
		}
		return CallDynamic(fn, args...), true
	case "apply":
		if len(args) > 1 {
			return CallDynamic(fn, IterValues(args[1])...), true
		}
		return CallDynamic(fn), true
	case "toString":
		return "function () { [native code] }", true
	}
	return nil, false
}

// asSlow is the non-generic slow path of As[T], keeping each As[T]
// instantiation tiny even across hundreds of distinct func/interface shapes.
//
//go:noinline
func asSlow(v Value, target reflect.Type) (any, bool) {
	if v == nil || v == Undefined || v == Null {
		return nil, false
	}
	if e, ok := ErrorOf(v); ok {
		if reflect.TypeOf(e).AssignableTo(target) {
			return e, true
		}
		if e.outer != nil && reflect.TypeOf(e.outer).AssignableTo(target) {
			return e.outer, true
		}
	}
	if target.Kind() == reflect.Func {
		_, callable := v.(Callable)
		rv := reflect.ValueOf(v)
		if (rv.Kind() == reflect.Func && !rv.IsNil()) || callable {
			return adaptFuncNoted(v, target), true
		}
	}
	if c, ok := v.(ViewAs); ok {
		if r, ok := c.ViewAs(reflect.Zero(target).Interface()); ok && r != nil {
			if reflect.TypeOf(r).AssignableTo(target) {
				return r, true
			}
		}
	}
	if r, ok := adoptPromiseReflect(v, target); ok {
		return r.Interface(), true
	}
	if r, ok := viewCollection(v, target); ok {
		return r.Interface(), true
	}
	if r, ok := generatorOf(v, target); ok {
		return r.Interface(), true
	}
	if r, ok := reshape(v, target); ok {
		return r.Interface(), true
	}
	// A TypeScript cast never fails at runtime: a value of another shape is
	// seen as the zero value of the Go type (traced when debugging).
	if traceThrows {
		ErrorLog(fmt.Sprintf("scriptgo: As[%v] of %T\n%s", target, v, debug.Stack()))
	}
	return nil, false
}

// asValueReflect converts v to target with the same semantics as As[T](v).
//
//go:noinline
func asValueReflect(v Value, target reflect.Type) reflect.Value {
	if v != nil {
		if rv := reflect.ValueOf(v); rv.Type().AssignableTo(target) {
			return rv.Convert(target)
		}
	}
	if r, ok := asSlow(v, target); ok && r != nil {
		if rv := reflect.ValueOf(r); rv.Type().AssignableTo(target) {
			return rv.Convert(target)
		}
	}
	return reflect.Zero(target)
}

// adaptFuncNoted is adaptFunc as an interface value, noting a callable
// object's Go func (FuncOrigin).
func adaptFuncNoted(v Value, t reflect.Type) any {
	out := adaptFunc(v, t).Interface()
	if _, ok := v.(Callable); ok && reflect.ValueOf(v).Kind() != reflect.Func {
		noteFuncOrigin(out, v)
	}
	return out
}

type fieldInspector interface {
	InspectFields() (string, []string, []Value)
}

// reshape copies an object of one shape into a new struct of pointer type t
// field by field: erased generics and anonymous object literals give one
// TypeScript type several Go structs.
func reshape(v Value, t reflect.Type) (reflect.Value, bool) {
	if t.Kind() == reflect.Struct && t.PkgPath() == "scriptgo/rt" && strings.HasPrefix(t.Name(), "Opt[") {
		// An optional value (rt.Opt[T]) of a present value: the value as T.
		out := reflect.New(t).Elem()
		out.FieldByName("V").Set(toReflect(v, out.FieldByName("V").Type()))
		out.FieldByName("Ok").SetBool(true)
		return out, true
	}
	if b, ok := embeddedBase(v, t); ok {
		return b, true
	}
	if o, ok := v.(optValuer); ok {
		// An optional value (rt.Opt) passed where any value goes: its value.
		return toReflect(o.OptValue(), t), true
	}
	if o, ok := v.(*Object); ok && t.Kind() == reflect.Pointer {
		// A plain object as Record<string, unknown>: a view of it.
		if rv, ok := reflect.Zero(t).Interface().(recordView); ok {
			if r := rv.viewObject(o); r != nil {
				return reflect.ValueOf(r), true
			}
		}
	}
	if t.Kind() != reflect.Pointer || t.Elem().Kind() != reflect.Struct {
		return reflect.Value{}, false
	}
	out := reflect.New(t.Elem())
	var setField func(k string, val Value)
	if ord, ok := out.Interface().(Ordered); ok {
		setField = func(k string, val Value) { structSetField(ord, k, val) }
	} else if dst, ok := out.Interface().(Fields); ok {
		if f, ok := dst.(interface{ MarkFake() }); ok {
			// Another value cast to a class (an instance of it was returned
			// as is): an instance whose members are the value's own
			// (rt.ScriptgoOverrides).
			f.MarkFake()
		}
		setField = func(k string, val Value) { dst.SetField(k, val) }
	} else {
		return reflect.Value{}, false
	}
	switch x := v.(type) {
	case *Object:
		for _, k := range x.keys {
			setField(k, x.Get(k))
		}
	case interface{ inspectRecord() ([]string, []Value) }:
		names, vals := x.inspectRecord()
		for i, k := range names {
			setField(k, vals[i])
		}
	case fieldInspector:
		_, names, vals := x.InspectFields()
		for i, k := range names {
			setField(k, vals[i])
		}
	case Ordered:
		_, names, vals := structInspect(x)
		for i, k := range names {
			setField(k, vals[i])
		}
	default:
		return reflect.Value{}, false
	}
	return out, true
}

// AsClass is v as I, the interface of a class C with subclasses: v itself
// when it is an instance, else an instance of C made from it (a value cast
// to the class, as a test's stand-in).
func AsClass[I, C any](v Value) I {
	if i, ok := v.(I); ok {
		return i
	}
	var zero I
	if IsNullish(v) {
		return zero
	}
	if i, ok := any(As[C](v)).(I); ok {
		return i
	}
	return zero
}

// fromDyn holds the generated dynamic-to-typed converters (as_X), so a
// typed Go callback called with JS values gets the struct or union it
// declares, as the generated code would convert it.
var fromDyn = map[reflect.Type]func(Value) reflect.Value{}

// RegisterAs registers the converter from a dynamic value to T.
func RegisterAs[T any](f func(Value) T) {
	t := reflect.TypeOf((*T)(nil)).Elem()
	fromDyn[t] = func(v Value) reflect.Value { return reflect.ValueOf(f(v)) }
}

// Callable is a function object with properties (a mock function, a
// function with fields): called through Call.
type Callable interface{ Call(args ...Value) Value }

// AssignAs stores v, converted to the type of *p, in *p (a dynamic write
// of a field whose Go type the caller does not spell).
func AssignAs[T any](p *T, v Value) { *p = As[T](v) }

// embeddedBase is the base class instance a subclass instance embeds, when
// t is that base's pointer type (a subclass struct starts with its base
// class pointer): an upcast decided at run time.
func embeddedBase(v Value, t reflect.Type) (reflect.Value, bool) {
	if t.Kind() != reflect.Pointer || t.Elem().Kind() != reflect.Struct {
		return reflect.Value{}, false
	}
	rv := reflect.ValueOf(v)
	for depth := 0; depth < 16 && rv.Kind() == reflect.Pointer && !rv.IsNil() && rv.Elem().Kind() == reflect.Struct; depth++ {
		s := rv.Elem()
		if s.NumField() == 0 || !s.Type().Field(0).Anonymous {
			break
		}
		rv = s.Field(0)
		if rv.Type() == t {
			if rv.IsNil() {
				break
			}
			return rv, true
		}
	}
	return reflect.Value{}, false
}
