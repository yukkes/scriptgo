package rt

import (
	"reflect"
	"sync"
	"sync/atomic"
)

// ThisFunc is a function that reads `this`: a class method taken from the
// class's prototype (Reflect.get(C.prototype, "m"), C.prototype.m), whose
// body runs on whatever object it is called with. f.call(obj, ...),
// f.apply(obj, args), f.bind(obj) and obj.m(...) for an object holding it
// pass obj as this; a plain call passes undefined.
type ThisFunc func(this Value, args ...Value) Value

// CtorFunc wraps a constructor function that uses `this` (CallFn) together with
// its typed allocation-and-init function (New: func(A1, ...) *Struct).
// Typed Construct0..4 sites dispatch directly to New without allocating a
// variadic []Value slice or boxing arguments; dynamic calls, .call/.apply/.bind,
// and typeof use CallFn.
type CtorFunc struct {
	CallFn ThisFunc
	New    any
}

// Call implements Callable so *CtorFunc is treated as a JS function by typeof
// and dynamic adapters.
func (c *CtorFunc) Call(args ...Value) Value {
	return c.CallFn(takeThis(), args...)
}

// Proto is C.prototype for a class whose methods the program takes from the
// prototype: its members are the methods, each a ThisFunc. Members assigned
// to it (a test replacing a prototype method) are kept too.
type Proto struct {
	name    string
	methods map[string]ThisFunc
	extra   map[string]Value
}

// NewProto is the prototype object of class name with the given methods.
func NewProto(name string, methods map[string]ThisFunc) *Proto {
	return &Proto{name: name, methods: methods}
}

func (p *Proto) GetField(name string) (Value, bool) {
	if v, ok := p.extra[name]; ok {
		return v, true
	}
	if m, ok := p.methods[name]; ok {
		return m, true
	}
	return nil, false
}

func (p *Proto) SetField(name string, v Value) bool {
	if p.extra == nil {
		p.extra = map[string]Value{}
	}
	p.extra[name] = v
	return true
}

func (p *Proto) JSString() string { return "[object Object]" }

// callThis calls fn as a method of this: a ThisFunc gets this directly; any
// other function may be a ThisFunc converted to a Go func type (a method
// taken from a prototype stored in a typed field), which takes this from
// pendingThis as it starts.
func callThis(fn Value, this Value, args []Value) Value {
	if f, ok := fn.(ThisFunc); ok {
		return f(this, args...)
	}
	if cf, ok := fn.(*CtorFunc); ok && cf != nil {
		return cf.CallFn(this, args...)
	}
	pendingThis = this
	defer func() { pendingThis = nil }()
	return CallDynamic(fn, args...)
}

// pendingThis is the receiver of the method call callThis is making, for a
// converted ThisFunc to take (JS runs on one thread).
var pendingThis Value

// takeThis is the pending receiver, or undefined; it is taken once.
func takeThis() Value {
	t := pendingThis
	pendingThis = nil
	if t == nil {
		return Undefined
	}
	return t
}

// IncProp is obj.name++ (post) or ++obj.name on a dynamic object, by delta
// (-1 for --): the old or the new number.
func IncProp(obj Value, name string, delta float64, post bool) float64 {
	old := ToNumber(GetProp(obj, name))
	SetProp(obj, name, old+delta)
	if post {
		return old
	}
	return old + delta
}

// IncIndex is obj[key]++ or ++obj[key] on a dynamic object.
func IncIndex(obj, key Value, delta float64, post bool) float64 {
	old := ToNumber(GetIndex(obj, key))
	SetIndex(obj, key, old+delta)
	if post {
		return old
	}
	return old + delta
}

var constructObjCache atomic.Pointer[Object]

var constructObjPool = sync.Pool{
	New: func() any {
		o := &Object{}
		o.keys = o.inK[:0]
		return o
	},
}

// Construct is new ctor(...args) on a dynamic constructor: a function that
// reads `this` (function Node(this, kind) { this.kind = kind }) gets a new
// object as this, which new yields unless the function returns an object;
// anything else (a class's constructor function) is called.
func Construct(ctor Value, args ...Value) Value {
	if cf, ok := ctor.(*CtorFunc); ok && cf != nil {
		ctor = cf.CallFn
	}
	if tf, ok := ctor.(ThisFunc); ok {
		obj := constructObjCache.Swap(nil)
		if obj == nil {
			obj = constructObjPool.Get().(*Object)
		}
		obj.constructing = true
		obj.discarded = false
		var poolBack bool
		defer func() {
			obj.constructing = false
			obj.discarded = false
			if poolBack {
				if !constructObjCache.CompareAndSwap(nil, obj) {
					constructObjPool.Put(obj)
				}
			}
		}()
		if r := tf(obj, args...); isConstructResult(r) {
			poolBack = obj.discarded && len(obj.keys) == 0 && obj.props == nil && (obj.syms == nil || len(*obj.syms) == 0)
			return r
		}
		return obj
	}
	return CallDynamic(ctor, args...)
}

// IsNewTarget reports whether this is the object new is constructing: a
// function whose this has a Go struct type allocates that struct instead
// and returns it.
func IsNewTarget(this Value) bool {
	o, ok := this.(*Object)
	if !ok || !o.constructing {
		return false
	}
	o.discarded = true
	return true
}

func isConstructResult(v Value) bool {
	switch v.(type) {
	case nil, bool, float64, string, *BigInt:
		return false
	}
	return !IsNullish(v)
}

func fromConstructResult[R any](v Value) R {
	if r, ok := v.(R); ok {
		return r
	}
	return fromConstructResultSlow[R](v)
}

//go:noinline
func fromConstructResultSlow[R any](v Value) R {
	var zero R
	if _, isOrd := any(zero).(Ordered); isOrd {
		if IsNullish(v) {
			return zero
		}
		return structFromDynReflect(v, reflect.TypeFor[R]()).Interface().(R)
	}
	return fromCallResultSlow[R](v)
}

// Typed constructor helpers. When new ctor(args...) targets a dynamic value
// holding a *CtorFunc (or a Go class constructor func), Construct0..4 dispatch
// directly to the typed allocator without allocating a variadic []Value slice
// or boxing arguments.

func Construct0[R any](ctor Value) R {
	if cf, ok := ctor.(*CtorFunc); ok && cf != nil {
		if fn, ok := cf.New.(func() R); ok {
			return fn()
		}
		if fn, ok := cf.New.(func() Value); ok {
			return fromConstructResult[R](fn())
		}
	}
	if fn, ok := ctor.(func() R); ok && fn != nil {
		return fn()
	}
	return constructFallback0[R](ctor)
}

//go:noinline
func constructFallback0[R any](ctor Value) R {
	return fromConstructResult[R](Construct(ctor))
}

func Construct1[A1, R any](ctor Value, a1 A1) R {
	if cf, ok := ctor.(*CtorFunc); ok && cf != nil {
		if fn, ok := cf.New.(func(A1) R); ok {
			return fn(a1)
		}
	}
	if fn, ok := ctor.(func(A1) R); ok && fn != nil {
		return fn(a1)
	}
	return constructFallback1[A1, R](ctor, a1)
}

//go:noinline
func constructFallback1[A1, R any](ctor Value, a1 A1) R {
	return fromConstructResult[R](Construct(ctor, callArg(a1)))
}

func Construct2[A1, A2, R any](ctor Value, a1 A1, a2 A2) R {
	if cf, ok := ctor.(*CtorFunc); ok && cf != nil {
		if fn, ok := cf.New.(func(A1, A2) R); ok {
			return fn(a1, a2)
		}
	}
	if fn, ok := ctor.(func(A1, A2) R); ok && fn != nil {
		return fn(a1, a2)
	}
	return constructFallback2[A1, A2, R](ctor, a1, a2)
}

//go:noinline
func constructFallback2[A1, A2, R any](ctor Value, a1 A1, a2 A2) R {
	return fromConstructResult[R](Construct(ctor, callArg(a1), callArg(a2)))
}

func Construct3[A1, A2, A3, R any](ctor Value, a1 A1, a2 A2, a3 A3) R {
	if cf, ok := ctor.(*CtorFunc); ok && cf != nil {
		if fn, ok := cf.New.(func(A1, A2, A3) R); ok {
			return fn(a1, a2, a3)
		}
	}
	if fn, ok := ctor.(func(A1, A2, A3) R); ok && fn != nil {
		return fn(a1, a2, a3)
	}
	return constructFallback3[A1, A2, A3, R](ctor, a1, a2, a3)
}

//go:noinline
func constructFallback3[A1, A2, A3, R any](ctor Value, a1 A1, a2 A2, a3 A3) R {
	return fromConstructResult[R](Construct(ctor, callArg(a1), callArg(a2), callArg(a3)))
}

func Construct4[A1, A2, A3, A4, R any](ctor Value, a1 A1, a2 A2, a3 A3, a4 A4) R {
	if cf, ok := ctor.(*CtorFunc); ok && cf != nil {
		if fn, ok := cf.New.(func(A1, A2, A3, A4) R); ok {
			return fn(a1, a2, a3, a4)
		}
	}
	if fn, ok := ctor.(func(A1, A2, A3, A4) R); ok && fn != nil {
		return fn(a1, a2, a3, a4)
	}
	return constructFallback4[A1, A2, A3, A4, R](ctor, a1, a2, a3, a4)
}

//go:noinline
func constructFallback4[A1, A2, A3, A4, R any](ctor Value, a1 A1, a2 A2, a3 A3, a4 A4) R {
	return fromConstructResult[R](Construct(ctor, callArg(a1), callArg(a2), callArg(a3), callArg(a4)))
}
