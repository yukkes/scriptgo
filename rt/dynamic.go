package rt

import (
	"fmt"
	"iter"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// All iterates a Map's entries in insertion order, as for-of over a Map does.
func (m *OrderedMap[K, V]) All() iter.Seq2[K, V] {
	return func(yield func(K, V) bool) {
		m.Entries(yield)
	}
}

// SymbolIterator is the well-known Symbol.iterator value.
var SymbolIterator = SymbolFor("Symbol.iterator")

// SymbolDispose and SymbolAsyncDispose are the well-known Explicit Resource
// Management symbols (Symbol.dispose and Symbol.asyncDispose).
var SymbolDispose = SymbolFor("Symbol.dispose")
var SymbolAsyncDispose = SymbolFor("Symbol.asyncDispose")

// SymbolToStringTag is the well-known Symbol.toStringTag.
var SymbolToStringTag = SymbolFor("Symbol.toStringTag")

func callWithThis(v, fn Value) Value {
	if tf, ok := fn.(ThisFunc); ok {
		return tf(v)
	}
	return CallDynamic(fn)
}

// Dispose invokes v[Symbol.dispose]() for a TypeScript `using` declaration.
// It must be called directly by defer: it recovers a pending exception so a
// throwing disposer wraps it in a SuppressedError, as the language specifies.
func Dispose(v Value) {
	finishDispose(recover(), func() { disposeSync(v) })
}

// AsyncDispose invokes v[Symbol.asyncDispose]() (awaiting the result) or falls
// back to v[Symbol.dispose]() for a TypeScript `await using` declaration.
// Like Dispose it must be called directly by defer.
func AsyncDispose(v Value) {
	finishDispose(recover(), func() { disposeAsync(v) })
}

// finishDispose runs one disposer at scope exit with r, the exception (if
// any) the scope is exiting with, and rethrows the resulting completion:
// a disposer error replaces normal completion and, when the scope was already
// throwing, becomes SuppressedError{error: disposer error, suppressed: r}.
func finishDispose(r any, call func()) {
	var pending *Thrown
	if r != nil {
		t, ok := AsThrown(r)
		if !ok {
			// A non-JS unwind (generator stop): dispose, then keep unwinding.
			call()
			panic(r)
		}
		pending = t
	}
	var failed *Thrown
	func() {
		defer func() {
			if r2 := recover(); r2 != nil {
				t, ok := AsThrown(r2)
				if !ok {
					panic(r2)
				}
				failed = t
			}
		}()
		call()
	}()
	switch {
	case failed != nil && pending != nil:
		Throw(NewSuppressedError(failed.Value, pending.Value, "An error was suppressed during disposal."))
	case failed != nil:
		panic(failed)
	case pending != nil:
		panic(pending)
	}
}

// NewSuppressedError is new SuppressedError(error, suppressed, message?).
func NewSuppressedError(err, suppressed Value, message ...string) *Error {
	msg := ""
	if len(message) > 0 {
		msg = message[0]
	}
	e := &Error{Name: "SuppressedError", Message: msg, Cause: Undefined, Code: Undefined}
	e.SetField("error", err)
	e.SetField("suppressed", suppressed)
	return e
}

func disposeSync(v Value) {
	if IsNullish(v) {
		return
	}
	switch d := v.(type) {
	case interface{ SymbolDispose() }:
		d.SymbolDispose()
		return
	case interface{ SymbolDispose() Value }:
		d.SymbolDispose()
		return
	}
	if fn := GetIndex(v, SymbolDispose); !IsNullish(fn) {
		callWithThis(v, fn)
	}
}

func disposeAsync(v Value) {
	if IsNullish(v) {
		return
	}
	switch d := v.(type) {
	case interface{ SymbolAsyncDispose() *Promise[Void] }:
		Await(d.SymbolAsyncDispose())
		return
	case interface{ SymbolAsyncDispose() *Promise[Value] }:
		Await(d.SymbolAsyncDispose())
		return
	case interface{ SymbolAsyncDispose() Value }:
		AwaitValue(d.SymbolAsyncDispose())
		return
	}
	if fn := GetIndex(v, SymbolAsyncDispose); !IsNullish(fn) {
		AwaitValue(callWithThis(v, fn))
		return
	}
	disposeSync(v)
}

// As unboxes a dynamic Value to a nilable Go type T, returning the zero value
// (nil) when v is nil, Undefined, or Null.
// ViewAs is implemented by a runtime object that can stand in as another
// Go type the code casts it to (process.stdin as a stream.Readable): given
// that type's zero value it returns the view.
type ViewAs interface {
	ViewAs(zero any) (Value, bool)
}

// Identity returns v unchanged, for use as a converter callback in AsArray,
// RecordFromDyn, and IterToSlice when the target element type is Value.
func Identity(v Value) Value { return v }

// Is reports whether v holds a value assignable to T (used for instanceof).
func Is[T any](v Value) bool {
	_, ok := v.(T)
	return ok
}

// IsMap reports whether v is a scriptgo Map (OrderedMap).
func IsMap(v Value) bool {
	_, ok := v.(interface{ KeysIter() })
	return ok
}

// IsSet reports whether v is a scriptgo Set (OrderedSet).
func IsSet(v Value) bool {
	_, ok := v.(interface {
		Clear()
		Size() float64
	})
	return ok
}

// OptGetProp returns v.key when v is non-nullish, or Undefined otherwise.
func OptGetProp(v Value, key string) Value {
	if IsNullish(v) {
		return Undefined
	}
	return GetProp(v, key)
}

func As[T any](v Value) T {
	if t, ok := v.(T); ok {
		return t
	}
	var zero T
	if r, ok := asSlow(v, reflect.TypeFor[T]()); ok {
		return r.(T)
	}
	return zero
}

// AsArray unboxes a dynamic Value into *Array[T]. If v is already *Array[T],
// it returns v directly without copying; if v is another *Array[U], it maps
// each element with conv.
func AsArray[T any](v Value, conv func(Value) T) *Array[T] {
	if a, ok := v.(*Array[T]); ok {
		return a
	}
	if v == nil || v == Undefined || v == Null || isNilPointer(v) {
		return nil // undefined, also as a typed nil pointer
	}
	if vals, ok := asArrayValues(v); ok {
		if a, ok := arrayViewOf[T](v, vals); ok {
			return a
		}
		if vals == nil {
			if isNilPointer(v) {
				return nil
			}
		}
		out := make([]T, len(vals))
		for i, x := range vals {
			out[i] = conv(x)
		}
		a := &Array[T]{Items: out}
		// Properties added to the array (a NodeArray's pos) stay visible.
		expandoShare(v, a)
		noteArrayView(a, v)
		return a
	}
	// A single non-array value (a flatMap callback may return either).
	return &Array[T]{Items: []T{conv(v)}}
}

// Keys iterates a Map's keys.
func (m *OrderedMap[K, V]) Keys() iter.Seq[K] {
	return func(yield func(K) bool) {
		m.Entries(func(k K, _ V) bool { return yield(k) })
	}
}

// Values iterates a Map's values.
func (m *OrderedMap[K, V]) Values() iter.Seq[V] {
	return func(yield func(V) bool) {
		m.Entries(func(_ K, v V) bool { return yield(v) })
	}
}

// Fields is implemented by generated class structs so dynamic code can read
// and write their fields by name.
type Fields interface {
	GetField(name string) (Value, bool)
	SetField(name string, v Value) bool
}

// Methods is implemented by generated class structs that enter rt.Value so
// dynamic method calls (e.g. via TS interfaces with optional methods) dispatch
// via a compile-time switch without reflect.MethodByName.
type Methods interface {
	CallMethod(name string, args ...Value) (Value, bool)
	HasMethod(name string) bool
}

// indexedValue is implemented by *Array[T] and *Record[V] for dynamic indexing.
type indexedValue interface {
	getIndexDyn(k Value) Value
	setIndexDyn(k Value, val Value)
}

// iterLike is implemented by iterables (*Array[T], *OrderedSet[T], *Segments, *Iter[T]).
type iterLike interface {
	iterValuesDyn() []Value
}

func hasDynMethod(v Value, name string) bool {
	if m, ok := v.(Methods); ok && m.HasMethod(name) {
		return true
	}
	if _, ok := v.(goArray); ok {
		return arrayMethods[name]
	}
	if _, ok := v.(mapCoreProvider); ok {
		return mapMethods[name]
	}
	if _, ok := v.(setCoreProvider); ok {
		return setMethods[name]
	}
	if _, ok := v.(string); ok {
		return stringMethods[name]
	}
	return false
}

// stringMethods are String.prototype's methods, read as values (s.repeat).
var stringMethods = map[string]bool{
	"at": true, "charAt": true, "charCodeAt": true, "codePointAt": true, "concat": true, "endsWith": true,
	"includes": true, "indexOf": true, "lastIndexOf": true, "localeCompare": true, "match": true, "matchAll": true,
	"normalize": true, "padEnd": true, "padStart": true, "repeat": true, "replace": true, "replaceAll": true,
	"search": true, "slice": true, "split": true, "startsWith": true, "substring": true, "substr": true,
	"toLowerCase": true, "toUpperCase": true, "toLocaleLowerCase": true, "toLocaleUpperCase": true,
	"toString": true, "trim": true, "trimEnd": true, "trimStart": true, "valueOf": true, "isWellFormed": true,
	"toWellFormed": true,
}

func callDynMethod(v Value, name string, args []Value) (Value, bool) {
	if m, ok := v.(Methods); ok {
		if res, found := m.CallMethod(name, args...); found {
			return res, true
		}
	}
	if _, ok := v.(goArray); ok {
		return arrayCallMethod(v, name, args)
	}
	if mp, ok := v.(mapCoreProvider); ok {
		return mapCallMethod(v, mp.mapCore(), name, args)
	}
	if sp, ok := v.(setCoreProvider); ok {
		return setCallMethod(v, sp.setCore(), name, args)
	}
	return nil, false
}

// GetIndex reads v[k] on a dynamic value.
func GetIndex(v Value, k Value) Value {
	if IsNullish(v) {
		Throw(NewTypeError("Cannot read properties of " + ToString(v)))
	}
	if ma, ok := v.(*MatchArray); ok {
		if f, ok := k.(float64); ok {
			n := int(f)
			if float64(n) == f && n >= 0 && n < len(ma.Items) {
				return ma.Items[n]
			}
			return Undefined
		}
	}
	if sym, ok := k.(*Symbol); ok {
		if o, ok := v.(*Object); ok {
			r, _ := o.SymGet(sym)
			return r
		}
		if t, ok := v.(interface{ jsToStringTag() string }); ok && sym == SymbolToStringTag {
			return t.jsToStringTag()
		}
	}
	if _, ok := v.(goArray); ok {
		return arrayGetIndex(v, k)
	}
	if x, ok := v.(indexedValue); ok {
		return x.getIndexDyn(k)
	}
	if s, ok := v.(string); ok {
		if n, ok := k.(float64); ok {
			if n >= 0 && n < StrLen(s) {
				return StrCharAt(s, n)
			}
			return Undefined
		}
	}
	if b, ok := v.(*Bytes); ok {
		if n, ok := k.(float64); ok {
			return b.At(n)
		}
	}
	if name := ToString(k); hasDynMethod(v, name) {
		return func(args ...Value) Value {
			res, _ := callDynMethod(v, name, args)
			return res
		}
	}
	return GetProp(v, ToString(k))
}

// SetIndex writes v[k] = val on a dynamic value.
func SetIndex(v Value, k Value, val Value) {
	if IsNullish(v) {
		Throw(NewTypeError("Cannot set properties of " + ToString(v)))
	}
	if sym, ok := k.(*Symbol); ok {
		if o, ok := v.(*Object); ok {
			o.SymSet(sym, val)
			return
		}
	}
	if _, ok := v.(goArray); ok {
		arraySetIndex(v, k, val)
		return
	}
	if x, ok := v.(indexedValue); ok {
		x.setIndexDyn(k, val)
		return
	}
	if b, ok := v.(*Bytes); ok {
		if n, ok := k.(float64); ok {
			b.Set(n, ToNumber(val))
			return
		}
	}
	SetProp(v, ToString(k), val)
}

// HasMethod reports whether v has a callable method named name.
func HasMethod(v Value, name string) bool {
	if IsNullish(v) {
		return false
	}
	if hasDynMethod(v, name) {
		return true
	}
	if _, ok := v.(*Bytes); ok {
		switch name {
		case "toString", "subarray", "slice", "equals", "indexOf", "includes":
			return true
		}
	}
	if f := GetProp(v, name); !IsNullish(f) {
		return true
	}
	return false
}

// CallMethod invokes v[name](args...) on a dynamic value without reflect.MethodByName.
func CallMethod(v Value, name string, args ...Value) Value {
	if IsNullish(v) {
		Throw(NewTypeError("Cannot read properties of " + ToString(v) + " (reading '" + name + "')"))
	}
	if res, found := callDynMethod(v, name, args); found {
		return res
	}
	if res, ok := funcMethod(v, name, args); ok {
		return res
	}
	switch x := v.(type) {
	case float64:
		// A timer id (setTimeout's result) used as Node's Timeout object.
		switch name {
		case "unref":
			UnrefTimer(x)
			return x
		case "ref":
			RefTimer(x)
			return x
		case "hasRef":
			return !loop.unref[x]
		case "refresh":
			RefreshTimer(x)
			return x
		}
	case string:
		switch name {
		case "replace":
			if len(args) >= 2 {
				if re, ok := args[0].(*RegExp); ok {
					return StrReplaceRe(x, re, ToString(args[1]))
				}
				return strings.Replace(x, ToString(args[0]), ToString(args[1]), 1)
			}
		case "split":
			if len(args) >= 1 {
				if re, ok := args[0].(*RegExp); ok {
					return StrSplitRe(x, re)
				}
				return StrSplit(x, ToString(args[0]))
			}
		case "toString":
			return x
		}
	case *Bytes:
		nums := func() []float64 {
			out := make([]float64, 0, len(args))
			for _, a := range args {
				if IsUndefined(a) {
					break
				}
				out = append(out, ToNumber(a))
			}
			return out
		}
		switch name {
		case "toString":
			if len(args) > 0 && !IsUndefined(args[0]) {
				return x.ToString(ToString(args[0]))
			}
			return x.ToString()
		case "subarray":
			return x.Subarray(nums()...)
		case "slice":
			return x.Slice(nums()...)
		case "equals":
			if len(args) > 0 {
				if o, ok := args[0].(*Bytes); ok {
					return x.Equals(o)
				}
			}
		case "indexOf":
			if len(args) > 0 {
				return x.IndexOf(args[0], nums()[min(1, len(nums())):]...)
			}
		case "includes":
			if len(args) > 0 {
				return x.IndexOf(args[0], nums()[min(1, len(nums())):]...) >= 0
			}
		}
	case interface{ Has(string) bool }:
		if name == "has" && len(args) > 0 {
			return x.Has(ToString(args[0]))
		}
	case interface{ Next() Value }:
		if name == "next" {
			return x.Next()
		}
	}
	if name == "toString" {
		// An object's own toString (a member it was given) runs; otherwise
		// the default conversion.
		switch v.(type) {
		case *Object, Ordered, Fields:
			if fn := GetProp(v, name); !IsNullish(fn) && isFuncValue(fn) {
				return callThis(fn, v, args)
			}
		}
		return ToString(v)
	}
	if str, ok := v.(string); ok {
		// String.prototype's methods: GetProp's method value for a
		// string calls back here, so it is not looked up again.
		if r, ok := strMethod(str, name, args); ok {
			return r
		}
		Throw(NewTypeError(strconv.Quote(str) + "." + name + " is not a function"))
	}
	if fn := GetProp(v, name); !IsNullish(fn) {
		return callThis(fn, v, args)
	}
	if traceThrows {
		ErrorLog(fmt.Sprintf("scriptgo: %T has no method %q", v, name))
	}
	Throw(NewTypeError(ToString(v) + "." + name + " is not a function"))
	return Undefined
}

// CallDynamic invokes a dynamic function value.
func CallDynamic(fn Value, args ...Value) Value {
	switch f := fn.(type) {
	case ThisFunc:
		return f(takeThis(), args...)
	case func(...Value) Value:
		return f(args...)
	case func(...Value):
		f(args...)
		return Undefined
	case func() Value:
		return f()
	case func():
		f()
		return Undefined
	case func(Value) Value:
		var a Value = Undefined
		if len(args) > 0 {
			a = args[0]
		}
		return f(a)
	case func(Value):
		var a Value = Undefined
		if len(args) > 0 {
			a = args[0]
		}
		f(a)
		return Undefined
	case func(Value, Value) Value:
		var a, b Value = Undefined, Undefined
		if len(args) > 0 {
			a = args[0]
		}
		if len(args) > 1 {
			b = args[1]
		}
		return f(a, b)
	case func(Value, Value):
		var a, b Value = Undefined, Undefined
		if len(args) > 0 {
			a = args[0]
		}
		if len(args) > 1 {
			b = args[1]
		}
		f(a, b)
		return Undefined
	case func(string) Value:
		var a string
		if len(args) > 0 {
			a = ToString(args[0])
		}
		return f(a)
	case func(string) string:
		var a string
		if len(args) > 0 {
			a = ToString(args[0])
		}
		return f(a)
	case func(string) bool:
		var a string
		if len(args) > 0 {
			a = ToString(args[0])
		}
		return f(a)
	case func(float64) Value:
		var a float64
		if len(args) > 0 {
			a = ToNumber(args[0])
		}
		return f(a)
	case func() float64:
		return BoxNum(f())
	case func() bool:
		return f()
	case func() string:
		return f()
	case func(Value) bool:
		var a Value = Undefined
		if len(args) > 0 {
			a = args[0]
		}
		return f(a)
	case func(float64) float64:
		var a float64
		if len(args) > 0 {
			a = ToNumber(args[0])
		}
		return BoxNum(f(a))
	case func(Value, Value, Value) Value:
		var a, b, c Value = Undefined, Undefined, Undefined
		if len(args) > 0 {
			a = args[0]
		}
		if len(args) > 1 {
			b = args[1]
		}
		if len(args) > 2 {
			c = args[2]
		}
		return f(a, b, c)
	case func(Value, Value, Value):
		var a, b, c Value = Undefined, Undefined, Undefined
		if len(args) > 0 {
			a = args[0]
		}
		if len(args) > 1 {
			b = args[1]
		}
		if len(args) > 2 {
			c = args[2]
		}
		f(a, b, c)
		return Undefined
	case func(Value, Value) bool:
		var a, b Value = Undefined, Undefined
		if len(args) > 0 {
			a = args[0]
		}
		if len(args) > 1 {
			b = args[1]
		}
		return f(a, b)
	case func(Value, float64) Value:
		var a Value = Undefined
		var b float64
		if len(args) > 0 {
			a = args[0]
		}
		if len(args) > 1 {
			b = ToNumber(args[1])
		}
		return f(a, b)
	case func(Value, float64) bool:
		var a Value = Undefined
		var b float64
		if len(args) > 0 {
			a = args[0]
		}
		if len(args) > 1 {
			b = ToNumber(args[1])
		}
		return f(a, b)
	case func(Value, float64):
		var a Value = Undefined
		var b float64
		if len(args) > 0 {
			a = args[0]
		}
		if len(args) > 1 {
			b = ToNumber(args[1])
		}
		f(a, b)
		return Undefined
	case func(Value) string:
		var a Value = Undefined
		if len(args) > 0 {
			a = args[0]
		}
		return f(a)
	case func(Value) float64:
		var a Value = Undefined
		if len(args) > 0 {
			a = args[0]
		}
		return BoxNum(f(a))
	case func(string):
		var a string
		if len(args) > 0 {
			a = ToString(args[0])
		}
		f(a)
		return Undefined
	case func(string, string) string:
		var a, b string
		if len(args) > 0 {
			a = ToString(args[0])
		}
		if len(args) > 1 {
			b = ToString(args[1])
		}
		return f(a, b)
	case func(string, string) bool:
		var a, b string
		if len(args) > 0 {
			a = ToString(args[0])
		}
		if len(args) > 1 {
			b = ToString(args[1])
		}
		return f(a, b)
	case func(string, Value) Value:
		var a string
		var b Value = Undefined
		if len(args) > 0 {
			a = ToString(args[0])
		}
		if len(args) > 1 {
			b = args[1]
		}
		return f(a, b)
	case func(string, Value):
		var a string
		var b Value = Undefined
		if len(args) > 0 {
			a = ToString(args[0])
		}
		if len(args) > 1 {
			b = args[1]
		}
		f(a, b)
		return Undefined
	case func(float64):
		var a float64
		if len(args) > 0 {
			a = ToNumber(args[0])
		}
		f(a)
		return Undefined
	case func(float64) bool:
		var a float64
		if len(args) > 0 {
			a = ToNumber(args[0])
		}
		return f(a)
	case func(float64) string:
		var a float64
		if len(args) > 0 {
			a = ToNumber(args[0])
		}
		return f(a)
	case func(float64, float64) float64:
		var a, b float64
		if len(args) > 0 {
			a = ToNumber(args[0])
		}
		if len(args) > 1 {
			b = ToNumber(args[1])
		}
		return BoxNum(f(a, b))
	case func(float64, float64) bool:
		var a, b float64
		if len(args) > 0 {
			a = ToNumber(args[0])
		}
		if len(args) > 1 {
			b = ToNumber(args[1])
		}
		return f(a, b)
	case func(bool) Value:
		var a bool
		if len(args) > 0 {
			a = Truthy(args[0])
		}
		return f(a)
	case func(bool) bool:
		var a bool
		if len(args) > 0 {
			a = Truthy(args[0])
		}
		return f(a)
	case func(bool):
		var a bool
		if len(args) > 0 {
			a = Truthy(args[0])
		}
		f(a)
		return Undefined
	}
	if m, ok := fn.(interface{ Call(...Value) Value }); ok {
		// (a callable object, such as a dynamic class: no reflection)
		return m.Call(args...)
	}
	if res, ok := callReflect(fn, args); ok {
		return res
	}
	Throw(NewTypeError("value is not a function"))
	return Undefined
}

// IsIterable reports whether v is a synchronous iterable (Map, Set, Array,
// Iter, Bytes, Headers, or any type with IteratorDyn).
func IsIterable(v Value) bool {
	if IsNullish(v) {
		return false
	}
	if _, ok := v.(iterLike); ok {
		return true
	}
	if _, ok := v.(goArray); ok {
		return true
	}
	if _, ok := v.(iterCoreProvider); ok {
		return true
	}
	if _, ok := v.(interface{ IteratorDyn() DynIter }); ok {
		return true
	}
	switch v.(type) {
	case *Segments, *Bytes:
		return true
	}
	return false
}

// IterValues collects elements of any JS iterable into a []Value slice.
func IterValues(v Value) []Value {
	if IsNullish(v) {
		return nil
	}
	if _, ok := v.(goArray); ok {
		vals, _ := asArrayValues(v)
		return vals
	}
	if _, ok := v.(iterCoreProvider); ok {
		return iterValuesReflect(v)
	}
	if it, ok := v.(iterLike); ok {
		return it.iterValuesDyn()
	}
	if it, ok := dynIterOf(v, false); ok {
		defer it.closeDyn()
		var out []Value
		for {
			x, ok := it.nextDyn()
			if !ok {
				return out
			}
			out = append(out, x)
		}
	}
	switch x := v.(type) {
	case string:
		chars := StrChars(x)
		out := make([]Value, len(chars))
		for i, c := range chars {
			out[i] = c
		}
		return out
	case *Segments:
		out := make([]Value, len(x.Items))
		for i, s := range x.Items {
			out[i] = s
		}
		return out
	case *Bytes:
		out := make([]Value, len(x.Data))
		for i, b := range x.Data {
			out[i] = float64(b)
		}
		return out
	case *Object:
		// An array-like ({ length: n, 0: ..., ... }), as Array.from reads it.
		if n, ok := x.Get("length").(float64); ok && n >= 0 && n == n {
			out := make([]Value, int(n))
			for i := range out {
				out[i] = x.Get(NumberToString(float64(i)))
			}
			return out
		}
	}
	return nil
}

// GetProp reads v[name] on a dynamic value.
func GetProp(v Value, name string) Value {
	if name == selfKey {
		return v
	}
	if IsNullish(v) {
		Throw(NewTypeError("Cannot read properties of " + ToString(v) + " (reading '" + name + "')"))
	}
	switch x := v.(type) {
	case *Object:
		return x.Get(name)
	case *MatchArray:
		switch name {
		case "index":
			return x.Index
		case "input":
			return x.Input
		case "groups":
			return x.Groups
		case "length":
			return float64(len(x.Items))
		}
	case *RegExp:
		switch name {
		case "source":
			return x.Source
		case "flags":
			return x.Flags
		case "lastIndex":
			return x.LastIndex
		}
	case *Error:
		if f, ok := x.GetField(name); ok {
			return f
		}
	case *Bytes:
		switch name {
		case "length", "byteLength":
			return float64(len(x.Data))
		case "byteOffset":
			return float64(0)
		}
		if idx, ok := arrayIndex(name); ok && int(idx) < len(x.Data) {
			return float64(x.Data[idx])
		}
	case string:
		if name == "length" {
			return BoxNum(StrLen(x))
		}
		if idx, ok := arrayIndex(name); ok && float64(idx) < StrLen(x) {
			return StrCharAt(x, float64(idx))
		}
	case goArray:
		if name == "length" {
			return BoxNum(float64(arrayLenDyn(x)))
		}
		if idx, ok := arrayIndex(name); ok && int(idx) < arrayLenDyn(x) {
			return arrayAtDyn(x, int(idx))
		}
	case Ordered:
		if f, ok := structGetField(x, name); ok {
			return f
		}
		return Undefined
	case Fields:
		if f, ok := x.GetField(name); ok {
			return f
		}
	}
	if hasDynMethod(v, name) {
		if _, isStr := v.(string); isStr {
			return func(args ...Value) Value { return CallMethod(v, name, args...) }
		}
		return func(args ...Value) Value {
			res, _ := callDynMethod(v, name, args)
			return res
		}
	}
	if x, ok := expandoGet(v, name); ok {
		return x
	}
	return Undefined
}

// SetProp writes v[name] = value on a dynamic value.
func SetProp(v Value, name string, value Value) {
	if IsNullish(v) {
		Throw(NewTypeError("Cannot set properties of " + ToString(v) + " (setting '" + name + "')"))
	}
	switch x := v.(type) {
	case *Object:
		x.Put(name, value)
		return
	case Ordered:
		if structSetField(x, name, value) {
			return
		}
	case Fields:
		if x.SetField(name, value) {
			return
		}
	}
	// A property the value's type does not declare.
	expandoSet(v, name, value)
}

// HasProp is the in operator on a dynamic value.
func HasProp(v Value, name string) bool {
	if IsNullish(v) {
		Throw(NewTypeError("Cannot use 'in' operator to search for '" + name + "' in " + ToString(v)))
	}
	if hasDynMethod(v, name) {
		return true
	}
	switch x := v.(type) {
	case *Object:
		return x.Has(name)
	case interface{ Has(string) bool }:
		return x.Has(name)
	case *Error:
		// cause and code are own properties only once set ("code" in err is
		// false for a plain new Error()).
		if name == "code" || name == "cause" {
			if !IsUndefined(x.ownField(name)) {
				return true
			}
			_, ok := x.extra[name]
			return ok
		}
		if _, ok := x.GetField(name); ok {
			return true
		}
		_, ok := expandoGet(v, name)
		return ok
	case *Bytes:
		if name == "length" || name == "byteLength" || name == "byteOffset" {
			return true
		}
		if idx, ok := arrayIndex(name); ok && int(idx) < len(x.Data) {
			return true
		}
	case goArray:
		if name == "length" {
			return true
		}
		if idx, ok := arrayIndex(name); ok {
			return arrayHasIndex(x, int(idx))
		}
	case *MatchArray:
		if name == "length" || name == "index" || name == "input" || name == "groups" {
			return true
		}
		if idx, ok := arrayIndex(name); ok && int(idx) < len(x.Items) {
			return true
		}
	case string:
		if name == "length" {
			return true
		}
		if idx, ok := arrayIndex(name); ok && float64(idx) < StrLen(x) {
			return true
		}
	case Ordered:
		val, ok := structGetField(x, name)
		if !ok {
			return false
		}
		if IsUndefined(val) {
			for _, k := range presentKeys(x) {
				if k == name {
					return true
				}
			}
			return false
		}
		return true
	case Fields:
		val, ok := x.GetField(name)
		if ok && IsUndefined(val) {
			// An optional field reads as undefined whether it is absent or
			// set to undefined: the object's own keys tell.
			if ins, isIns := v.(Inspectable); isIns {
				for _, k := range presentKeys(ins) {
					if k == name {
						return true
					}
				}
				return false
			}
		}
		if !ok {
			_, ok = expandoGet(v, name)
		}
		return ok
	}
	if _, ok := expandoGet(v, name); ok {
		return true
	}
	return false
}

// DeleteProp is the delete operator on a dynamic value.
func DeleteProp(v Value, name string) bool {
	if IsNullish(v) {
		Throw(NewTypeError("Cannot convert undefined or null to object"))
	}
	switch x := v.(type) {
	case *Object:
		return x.Delete(name)
	case interface{ Delete(string) bool }:
		return x.Delete(name)
	case goArray:
		if idx, ok := arrayIndex(name); ok {
			arrayDeleteIndex(x, int(idx))
			return true
		}
	}
	return true
}

// NewTypeError is new TypeError(message).
func NewTypeError(message string, opts ...Value) *Error {
	e := NewError(message, opts...)
	e.Name = "TypeError"
	return e
}

// MathMax is Math.max.
func MathMax(xs ...float64) float64 {
	r := math.Inf(-1)
	for _, x := range xs {
		if math.IsNaN(x) {
			return x
		}
		if x > r || (x == 0 && r == 0 && !math.Signbit(x)) {
			r = x
		}
	}
	return r
}

// MathMin is Math.min.
func MathMin(xs ...float64) float64 {
	r := math.Inf(1)
	for _, x := range xs {
		if math.IsNaN(x) {
			return x
		}
		if x < r || (x == 0 && r == 0 && math.Signbit(x)) {
			r = x
		}
	}
	return r
}

// MathRound is Math.round: halves round toward +Infinity.
func MathRound(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	return math.Floor(x + 0.5)
}

// ObjectKeys is Object.keys for dynamic values.
func ObjectKeys(v Value) *Array[string] {
	if IsNullish(v) {
		return NewArray[string]()
	}
	switch x := v.(type) {
	case *Object:
		return x.Keys()
	case interface{ inspectRecord() ([]string, []Value) }:
		ks, _ := x.inspectRecord()
		return NewArray(ks...)
	case Inspectable:
		_, ks, _ := x.InspectFields()
		return NewArray(ks...)
	case Ordered:
		_, ks, _ := structInspect(x)
		return NewArray(ks...)
	}
	return NewArray(ObjectKeysAny(v)...)
}

// ObjectValues is Object.values for dynamic values.
func ObjectValues(v Value) *Array[Value] {
	if IsNullish(v) {
		return NewArray[Value]()
	}
	switch x := v.(type) {
	case *Object:
		out := make([]Value, len(x.keys))
		for i, k := range x.keys {
			out[i] = x.Get(k)
		}
		return &Array[Value]{Items: out}
	case interface{ inspectRecord() ([]string, []Value) }:
		_, vs := x.inspectRecord()
		return &Array[Value]{Items: vs}
	case Inspectable:
		_, _, vs := x.InspectFields()
		return &Array[Value]{Items: vs}
	case Ordered:
		_, _, vs := structInspect(x)
		return &Array[Value]{Items: vs}
	case goArray:
		ks := ObjectKeysAny(x)
		out := make([]Value, len(ks))
		for i, k := range ks {
			out[i] = GetProp(x, k)
		}
		return &Array[Value]{Items: out}
	}
	return NewArray[Value]()
}

// ObjectEntries is Object.entries for dynamic values.
func ObjectEntries(v Value) *Array[*Array[Value]] {
	if IsNullish(v) {
		return NewArray[*Array[Value]]()
	}
	switch x := v.(type) {
	case *Object:
		out := make([]*Array[Value], len(x.keys))
		for i, k := range x.keys {
			out[i] = NewArray[Value](k, x.Get(k))
		}
		return &Array[*Array[Value]]{Items: out}
	case interface{ inspectRecord() ([]string, []Value) }:
		ks, vs := x.inspectRecord()
		out := make([]*Array[Value], len(ks))
		for i, k := range ks {
			out[i] = NewArray[Value](k, vs[i])
		}
		return &Array[*Array[Value]]{Items: out}
	case Inspectable:
		_, ks, vs := x.InspectFields()
		out := make([]*Array[Value], len(ks))
		for i, k := range ks {
			out[i] = NewArray[Value](k, vs[i])
		}
		return &Array[*Array[Value]]{Items: out}
	case Ordered:
		_, ks, vs := structInspect(x)
		out := make([]*Array[Value], len(ks))
		for i, k := range ks {
			out[i] = NewArray[Value](k, vs[i])
		}
		return &Array[*Array[Value]]{Items: out}
	case goArray:
		ks := ObjectKeysAny(x)
		out := make([]*Array[Value], len(ks))
		for i, k := range ks {
			out[i] = NewArray[Value](k, GetProp(x, k))
		}
		return &Array[*Array[Value]]{Items: out}
	}
	return NewArray[*Array[Value]]()
}

// ObjectAssign is Object.assign for dynamic objects.
func ObjectAssign(target Value, sources ...Value) Value {
	for _, src := range sources {
		if IsNullish(src) {
			continue
		}
		switch s := src.(type) {
		case *Object:
			for _, k := range s.keys {
				SetProp(target, k, s.Get(k))
			}
		case interface{ inspectRecord() ([]string, []Value) }:
			ks, vs := s.inspectRecord()
			for i, k := range ks {
				SetProp(target, k, vs[i])
			}
		case Inspectable:
			_, ks, vs := s.InspectFields()
			for i, k := range ks {
				SetProp(target, k, vs[i])
			}
		case Ordered:
			_, ks, vs := structInspect(s)
			for i, k := range ks {
				SetProp(target, k, vs[i])
			}
		}
	}
	return target
}

// Symbol is a JavaScript Symbol value compared by pointer identity.
type Symbol struct {
	Description string
}

// JSString is Symbol.prototype.toString.
func (s *Symbol) JSString() string {
	return "Symbol(" + s.Description + ")"
}

// NewSymbol is Symbol(description).
func NewSymbol(desc ...string) *Symbol {
	d := ""
	if len(desc) > 0 {
		d = desc[0]
	}
	return &Symbol{Description: d}
}

var symbolRegistry sync.Map // string -> *Symbol

// SymbolFor is Symbol.for(key).
func SymbolFor(key string) *Symbol {
	if v, ok := symbolRegistry.Load(key); ok {
		return v.(*Symbol)
	}
	sym, _ := symbolRegistry.LoadOrStore(key, &Symbol{Description: key})
	return sym.(*Symbol)
}

// StructuredClone deep-clones JSON-like values, arrays, objects, Maps, Sets, Dates, Bytes, and RegExps,
// preserving circular references.
func StructuredClone[T any](v T) T {
	return cloneValue(any(v), map[any]Value{}).(T)
}

func cloneValue(v Value, seen map[any]Value) Value {
	switch x := v.(type) {
	case nil, UndefinedType, NullType, bool, float64, string, *Symbol:
		return v
	case *RegExp:
		if x == nil {
			return v
		}
		return NewRegExp(x.Source, x.Flags)
	case *Date:
		if x == nil {
			return v
		}
		return NewDate(x.GetTime())
	case *Bytes:
		if x == nil {
			return v
		}
		cp := make([]byte, len(x.Data))
		copy(cp, x.Data)
		return BytesFromSlice(cp, x.IsBuffer)
	case *Object:
		if x == nil {
			return v
		}
		if c, ok := seen[x]; ok {
			return c
		}
		o := NewObject()
		seen[x] = o
		for _, k := range x.keys {
			o.Put(k, cloneValue(x.Get(k), seen))
		}
		return o
	case *Array[Value]:
		if x == nil {
			return v
		}
		if c, ok := seen[x]; ok {
			return c
		}
		x.dense()
		out := &Array[Value]{Items: make([]Value, len(x.Items))}
		seen[x] = out
		for i, it := range x.Items {
			out.Items[i] = cloneValue(it, seen)
		}
		return out
	case *Array[float64]:
		if x == nil {
			return v
		}
		return &Array[float64]{Items: append([]float64(nil), x.Dense()...)}
	case *Array[string]:
		if x == nil {
			return v
		}
		return &Array[string]{Items: append([]string(nil), x.Dense()...)}
	case *Array[bool]:
		if x == nil {
			return v
		}
		return &Array[bool]{Items: append([]bool(nil), x.Dense()...)}
	case *Record[Value]:
		if x == nil {
			return v
		}
		if c, ok := seen[x]; ok {
			return c
		}
		rec := NewRecord[Value](nil, nil)
		seen[x] = rec
		ks, vs := x.inspectRecord()
		for i, k := range ks {
			rec.Set(k, cloneValue(vs[i], seen))
		}
		return rec
	case *Record[float64]:
		if x == nil {
			return v
		}
		return NewRecord(x.Keys().Items, x.Values().Items)
	case *Record[string]:
		if x == nil {
			return v
		}
		return NewRecord(x.Keys().Items, x.Values().Items)
	case *Record[bool]:
		if x == nil {
			return v
		}
		return NewRecord(x.Keys().Items, x.Values().Items)
	}
	return v
}

// SameFunc reports whether two listener values are the same function, the
// way EventEmitter compares listeners. Go func values are compared by code
// pointer, so two closures of one function literal compare equal.
func SameFunc(a, b Value) bool {
	if a == nil || b == nil {
		return a == b
	}
	return StrictEquals(a, b)
}

// SetPropOK is SetProp reporting whether the property could be written (a
// Go method of a struct cannot be replaced).
func SetPropOK(v Value, name string, value Value) bool {
	switch x := v.(type) {
	case *Object:
		x.Put(name, value)
		return true
	case Ordered:
		return structSetField(x, name, value)
	case Fields:
		return x.SetField(name, value)
	}
	return false
}

// HasIndex is `k in v` for a key that may be a symbol.
func HasIndex(v Value, k Value) bool {
	if sym, ok := k.(*Symbol); ok {
		if o, ok := v.(*Object); ok {
			_, has := o.SymGet(sym)
			return has
		}
	}
	return HasProp(v, ToString(k))
}

// ObjectGetOwnPropertySymbols is Object.getOwnPropertySymbols.
func ObjectGetOwnPropertySymbols(v Value) *Array[Value] {
	out := NewArray[Value]()
	if IsNullish(v) {
		Throw(NewTypeError("Cannot convert undefined or null to object"))
	}
	if o, ok := v.(*Object); ok {
		for _, p := range o.syms {
			out.Push(p.sym)
		}
	}
	return out
}

// EnumSet adds member key = val to enum object e, with the reverse mapping
// e[val] = key that a numeric member also gets (E[E["A"] = 0] = "A").
func EnumSet(e Value, key string, val Value) {
	SetProp(e, key, val)
	if f, ok := val.(float64); ok {
		SetIndex(e, f, key)
	}
}

// SpreadArg is element k of a spread argument f(...xs) (undefined past its end).
func SpreadArg(xs Value, k int) Value {
	items := IterValues(xs)
	if k < len(items) {
		return items[k]
	}
	return Undefined
}

// SpreadRest is the elements of a spread argument from k on, for a rest parameter.
func SpreadRest[T any](xs Value, k int, conv func(Value) T) []T {
	items := IterValues(xs)
	if k >= len(items) {
		return nil
	}
	out := make([]T, 0, len(items)-k)
	for _, v := range items[k:] {
		out = append(out, conv(v))
	}
	return out
}

// ObjectGetOwnPropertyNames is Object.getOwnPropertyNames: the own string
// keys, non-enumerable ones included.
func ObjectGetOwnPropertyNames(v Value) *Array[string] {
	if IsNullish(v) {
		Throw(NewTypeError("Cannot convert undefined or null to object"))
	}
	if o, ok := v.(*Object); ok {
		out := append([]string(nil), o.keys...)
		seen := make(map[string]bool, len(out))
		for _, k := range out {
			seen[k] = true
		}
		var hidden []string
		if o.props != nil {
			for k := range o.props {
				if !seen[k] {
					hidden = append(hidden, k)
				}
			}
		}
		sort.Strings(hidden)
		return NewArray(append(out, hidden...)...)
	}
	keys := ObjectKeys(v)
	if _, ok := v.(goArray); ok {
		keys.Push("length")
	}
	return keys
}

// ObjectWithPrototype is Object.create(proto) or Object.setPrototypeOf(o,
// proto) for a prototype other than null or Object.prototype, which the
// runtime does not model: it throws rather than ignore the prototype.
func ObjectWithPrototype(proto Value) Value {
	Throw(NewTypeError("scriptgo: objects with a custom prototype are not supported"))
	return Undefined
}

// FuncLength is a function's length: the number of its Go parameters, not
// counting a variadic (rest) one.
func FuncLength(f Value) float64 {
	t := reflect.TypeOf(f)
	if t == nil || t.Kind() != reflect.Func {
		return 0
	}
	n := t.NumIn()
	if t.IsVariadic() {
		n--
	}
	return float64(n)
}

// Spread1..Spread4 are f(...xs) onto f's 1..4 fixed parameters, with xs
// evaluated once: element i converted by conv i (undefined past the end).
func Spread1[A any](xs Value, a func(Value) A) A { return a(SpreadArg(xs, 0)) }
func Spread2[A, B any](xs Value, a func(Value) A, b func(Value) B) (A, B) {
	items := IterValues(xs)
	return a(spreadAt(items, 0)), b(spreadAt(items, 1))
}
func Spread3[A, B, C any](xs Value, a func(Value) A, b func(Value) B, c func(Value) C) (A, B, C) {
	items := IterValues(xs)
	return a(spreadAt(items, 0)), b(spreadAt(items, 1)), c(spreadAt(items, 2))
}
func Spread4[A, B, C, D any](xs Value, a func(Value) A, b func(Value) B, c func(Value) C, d func(Value) D) (A, B, C, D) {
	items := IterValues(xs)
	return a(spreadAt(items, 0)), b(spreadAt(items, 1)), c(spreadAt(items, 2)), d(spreadAt(items, 3))
}

func spreadAt(items []Value, i int) Value {
	if i < len(items) {
		return items[i]
	}
	return Undefined
}
