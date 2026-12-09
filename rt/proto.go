package rt

import (
	"sync"
	"sync/atomic"
)

// ThisFunc is a function that reads `this`: a class method taken from the
// class's prototype (Reflect.get(C.prototype, "m"), C.prototype.m), whose
// body runs on whatever object it is called with. f.call(obj, ...),
// f.apply(obj, args), f.bind(obj) and obj.m(...) for an object holding it
// pass obj as this; a plain call passes undefined.
type ThisFunc func(this Value, args ...Value) Value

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
			poolBack = obj.discarded && len(obj.keys) == 0 && obj.props == nil && len(obj.syms) == 0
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
