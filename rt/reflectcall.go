package rt

import (
	"fmt"
	"reflect"
	"runtime/debug"
	"strings"
	"sync"
	"unsafe"
)

// Calling Go functions of any signature with dynamic arguments. Generated
// code calls statically typed functions directly; these helpers serve values
// that crossed into rt.Value (callbacks stored in objects, functions passed
// through `any`, bound functions). They use reflect.Value.Call and MakeFunc,
// which do not defeat the linker's dead-code elimination (only method lookup
// by name does).

var valueType = reflect.TypeOf((*Value)(nil)).Elem()

var float64Type = reflect.TypeFor[float64]()

var boolType = reflect.TypeFor[bool]()

var optValuerType = reflect.TypeOf((*optValuer)(nil)).Elem()

var bytesType = reflect.TypeOf((*Bytes)(nil))

var (
	undefReflectVal = func() reflect.Value {
		var u Value = Undefined
		return reflect.ValueOf(&u).Elem()
	}()
	nullReflectVal = func() reflect.Value {
		var n Value = Null
		return reflect.ValueOf(&n).Elem()
	}()
	trueReflectVal     = reflect.ValueOf(true)
	falseReflectVal    = reflect.ValueOf(false)
	optTrueReflectVal  = reflect.ValueOf(Opt[bool]{V: true, Ok: true})
	optFalseReflectVal = reflect.ValueOf(Opt[bool]{V: false, Ok: true})
)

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
		if t == valueType {
			if v == Null {
				return nullReflectVal
			}
			return undefReflectVal
		}
		if t.Kind() == reflect.Interface && valueType.AssignableTo(t) {
			if v == Null {
				return nullReflectVal.Convert(t)
			}
			return undefReflectVal.Convert(t)
		}
		return reflect.Zero(t)
	}
	rv := reflect.ValueOf(v)
	if rv.Type() == t || rv.Type().AssignableTo(t) {
		return rv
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
		if Truthy(v) {
			return trueReflectVal
		}
		return falseReflectVal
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
		switch t {
		case optBoolType:
			if Truthy(v) {
				return optTrueReflectVal
			}
			return optFalseReflectVal
		case optF64Type:
			return reflect.ValueOf(Opt[float64]{V: ToNumber(v), Ok: true})
		case optStringType:
			return reflect.ValueOf(Opt[string]{V: ToString(v), Ok: true})
		}
		if strings.HasPrefix(t.Name(), "Opt[") {
			out := reflect.New(t).Elem()
			out.Field(0).Set(toReflect(v, t.Field(0).Type))
			out.Field(1).SetBool(true)
			return out
		}
	}
	return reflect.Zero(t)
}

// 2-way set-associative cache for adaptFunc keyed by (fnType, fnData, target).
// Keeping fnHold strongly referenced while an entry resides in the cache
// guarantees GC cannot free and reuse fnData for a different closure.
const adaptCacheBuckets = 256

type adaptCacheEntry struct {
	fnTyp   uintptr
	fnData  unsafe.Pointer
	target  reflect.Type
	fnHold  Value
	adapted reflect.Value
	iface   any
}

type adaptCacheBucket struct {
	ways [2]adaptCacheEntry
	next uint8
}

var (
	adaptCacheMu sync.Mutex
	adaptCache   [adaptCacheBuckets]adaptCacheBucket
)

const (
	adaptParamDirect uint8 = iota
	adaptParamDirectVal
	adaptParamAssign
	adaptParamUnboxVal
	adaptParamFull
	adaptParamUndef
)

const (
	adaptRetVoid uint8 = iota
	adaptRetZero
	adaptRetDirect
	adaptRetDirectVal
	adaptRetAssign
	adaptRetFull
)

func adaptFuncCached(fn Value, t reflect.Type) (reflect.Value, any) {
	rv := reflect.ValueOf(fn)
	if rv.Kind() != reflect.Func || rv.IsNil() {
		v := buildAdaptFunc(fn, rv, t)
		return v, v.Interface()
	}
	ef := *(*ifaceHeader)(unsafe.Pointer(&fn))
	tf := *(*ifaceHeader)(unsafe.Pointer(&t))
	h := ef.tab ^ uintptr(ef.data) ^ uintptr(tf.data)
	idx := (h ^ (h >> 16) ^ (h >> 8)) & (adaptCacheBuckets - 1)

	adaptCacheMu.Lock()
	b := &adaptCache[idx]
	if b.ways[0].fnData == ef.data && b.ways[0].fnTyp == ef.tab && b.ways[0].target == t {
		av, iv := b.ways[0].adapted, b.ways[0].iface
		b.next = 1
		adaptCacheMu.Unlock()
		return av, iv
	}
	if b.ways[1].fnData == ef.data && b.ways[1].fnTyp == ef.tab && b.ways[1].target == t {
		av, iv := b.ways[1].adapted, b.ways[1].iface
		b.next = 0
		adaptCacheMu.Unlock()
		return av, iv
	}
	adaptCacheMu.Unlock()

	av := buildAdaptFunc(fn, rv, t)
	iv := av.Interface()

	adaptCacheMu.Lock()
	b = &adaptCache[idx]
	slot := b.next & 1
	b.ways[slot] = adaptCacheEntry{
		fnTyp:   ef.tab,
		fnData:  ef.data,
		target:  t,
		fnHold:  fn,
		adapted: av,
		iface:   iv,
	}
	b.next = slot ^ 1
	adaptCacheMu.Unlock()
	return av, iv
}

// adaptFunc wraps a function value as a Go function of type t.
func adaptFunc(fn Value, t reflect.Type) reflect.Value {
	av, _ := adaptFuncCached(fn, t)
	return av
}

func buildAdaptFunc(fn Value, rv reflect.Value, t reflect.Type) reflect.Value {
	if _, isThis := fn.(ThisFunc); !isThis && rv.Kind() == reflect.Func && !rv.IsNil() {
		srcType := rv.Type()
		if !srcType.IsVariadic() && !t.IsVariadic() {
			return buildDirectAdaptFunc(rv, srcType, t)
		}
	}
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

// buildDirectAdaptFunc adapts a concrete non-variadic Go func directly to
// target signature t via a single rv.Call, avoiding the fromReflect ->
// CallDynamic -> callReflect -> toReflect round-trip.
func buildDirectAdaptFunc(rv reflect.Value, srcType, t reflect.Type) reflect.Value {
	srcN := srcType.NumIn()
	dstN := t.NumIn()
	kinds := make([]uint8, srcN)
	srcIns := make([]reflect.Type, srcN)
	var undefs []reflect.Value
	for i := 0; i < srcN; i++ {
		st := srcType.In(i)
		srcIns[i] = st
		if i >= dstN {
			kinds[i] = adaptParamUndef
			if undefs == nil {
				undefs = make([]reflect.Value, srcN)
			}
			undefs[i] = toReflect(Undefined, st)
			continue
		}
		dt := t.In(i)
		switch {
		case dt == st:
			if dt == valueType {
				kinds[i] = adaptParamDirectVal
			} else {
				kinds[i] = adaptParamDirect
			}
		case dt == valueType:
			kinds[i] = adaptParamUnboxVal
		case dt.AssignableTo(st) && !dt.Implements(optValuerType):
			kinds[i] = adaptParamAssign
		default:
			kinds[i] = adaptParamFull
		}
	}

	var retKind uint8
	var dstOutT reflect.Type
	var zeroOut []reflect.Value
	switch {
	case t.NumOut() == 0:
		retKind = adaptRetVoid
	case srcType.NumOut() == 0:
		retKind = adaptRetZero
		zeroOut = []reflect.Value{toReflect(Undefined, t.Out(0))}
	default:
		so := srcType.Out(0)
		do := t.Out(0)
		dstOutT = do
		switch {
		case so == do:
			if so == valueType {
				retKind = adaptRetDirectVal
			} else {
				retKind = adaptRetDirect
			}
		case so != valueType && !so.Implements(optValuerType) && so.AssignableTo(do):
			retKind = adaptRetAssign
		default:
			retKind = adaptRetFull
		}
	}

	return reflect.MakeFunc(t, func(in []reflect.Value) []reflect.Value {
		var callIn []reflect.Value
		if srcN > 0 {
			var buf [8]reflect.Value
			if srcN <= len(buf) {
				callIn = buf[:srcN]
			} else {
				callIn = make([]reflect.Value, srcN)
			}
			for i := 0; i < srcN; i++ {
				switch kinds[i] {
				case adaptParamDirect:
					callIn[i] = in[i]
				case adaptParamDirectVal:
					if in[i].IsNil() {
						callIn[i] = undefReflectVal
					} else {
						callIn[i] = in[i]
					}
				case adaptParamAssign:
					callIn[i] = in[i]
				case adaptParamUnboxVal:
					if !in[i].IsNil() {
						el := in[i].Elem()
						if el.Type().AssignableTo(srcIns[i]) {
							callIn[i] = el
							continue
						}
					}
					callIn[i] = toReflect(fromReflect(in[i]), srcIns[i])
				case adaptParamUndef:
					callIn[i] = undefs[i]
				default:
					callIn[i] = toReflect(fromReflect(in[i]), srcIns[i])
				}
			}
		}
		out := rv.Call(callIn)
		switch retKind {
		case adaptRetVoid:
			return nil
		case adaptRetZero:
			return zeroOut
		case adaptRetDirect:
			return out
		case adaptRetDirectVal:
			if out[0].IsNil() {
				out[0] = undefReflectVal
			}
			return out
		case adaptRetAssign:
			return out
		default:
			out[0] = toReflect(fromReflect(out[0]), dstOutT)
			return out
		}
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
	var inBuf [8]reflect.Value
	var in []reflect.Value
	if t.IsVariadic() {
		capN := n - 1
		if len(args) > capN {
			capN = len(args)
		}
		if capN > 0 {
			if capN <= len(inBuf) {
				in = inBuf[:0]
			} else {
				in = make([]reflect.Value, 0, capN)
			}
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
		if n <= len(inBuf) {
			in = inBuf[:n]
		} else {
			in = make([]reflect.Value, n)
		}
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
	if cf, ok := fn.(*CtorFunc); ok && cf != nil {
		fn = cf.CallFn
	}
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
	if r, ok := convertArrayReflect(v, target); ok {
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
		} else if rv.Kind() == reflect.Pointer && rv.IsNil() {
			// A nil struct pointer (an absent optional result) stays absent
			// when converted to another struct type, not an empty struct.
			return reflect.Zero(target)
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
	_, out := adaptFuncCached(v, t)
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

// convertArrayReflect converts an array to an array of another element type
// (an Array[*Model] where an Array[Value] or Array[*Other] is wanted): a new
// array whose elements are the source's, each converted to the element type.
func convertArrayReflect(v Value, target reflect.Type) (reflect.Value, bool) {
	if target.Kind() != reflect.Pointer || isNilPointer(v) {
		return reflect.Value{}, false
	}
	if _, ok := reflect.Zero(target).Interface().(goArray); !ok {
		return reflect.Value{}, false
	}
	src, ok := v.(goArray)
	if !ok {
		return reflect.Value{}, false
	}
	itemsField, ok := target.Elem().FieldByName("Items")
	if !ok || itemsField.Type.Kind() != reflect.Slice {
		return reflect.Value{}, false
	}
	src.ensureDense()
	n := int(src.Length())
	elem := itemsField.Type.Elem()
	items := reflect.MakeSlice(itemsField.Type, n, n)
	for i := 0; i < n; i++ {
		items.Index(i).Set(asValueReflect(src.atValueInt(i), elem))
	}
	out := reflect.New(target.Elem())
	out.Elem().FieldByName("Items").Set(items)
	return out, true
}
