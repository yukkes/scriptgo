package rt

import "sort"

const recSmallCap = 6

type recEntry struct {
	k string
	v Value
}

type recordCore struct {
	index   map[string]int // nil while len(entries) <= recSmallCap (linear scan)
	entries []recEntry
	// obj, when set, is the plain object this record views: a dynamic
	// object used as Record<string, unknown> stays one object, so writes
	// through either are seen by both (JavaScript has only the one).
	obj *Object
	// view, when set, is a non-*Object JS object (e.g. *Array[T] or Ordered
	// struct) that a Record[Value] views without copying its properties.
	view Value
	// prim is the primitive (number, string, boolean) a record was
	// converted from: a value typed as a record that is not an object at
	// run time (`JSON.parse(text) as T`). It is seen as that value.
	prim Value
	// src is the object (a struct) this record was copied from: the same
	// object in JavaScript, so === and Set/Map keys compare it.
	src Value
	// fromArray marks a record converted from an array (a value typed
	// Record | null that is an array at run time): Array.isArray holds.
	fromArray  bool
	hasDeleted bool
}

type recordCoreProvider interface {
	recCore() *recordCore
}

func (c *recordCore) recCore() *recordCore { return c }

// Record is a plain object used as a dictionary: a TypeScript type made only
// of a string index signature, such as Record<string, V>. Its keys follow
// JavaScript's property order: integer keys ascending, then the other keys in
// insertion order.
type Record[V any] struct {
	recordCore
	_ [0]V
}

func (c *recordCore) identity() Value {
	if c.obj != nil {
		return c.obj
	}
	if c.view != nil {
		if c.src != nil {
			return c.src
		}
		return c.view
	}
	return c.src
}

// ObjectIdentity is the object a converted value stands for (a record
// viewing or copied from an object), for === and Set/Map keys; nil when v
// is itself the object.
func ObjectIdentity(v Value) Value {
	if x, ok := v.(interface{ identity() Value }); ok {
		return x.identity()
	}
	return nil
}

func (c *recordCore) arrayOrigin() bool { return c != nil && c.fromArray }

// asArrayView is the value v stands for when v is a record converted from a
// non-object (a value typed as a record that is an array or a primitive at
// run time), so equality, printing and JSON see it; otherwise v.
func asArrayView(v Value) Value {
	r, ok := v.(interface {
		arrayOrigin() bool
		primOrigin() Value
		viewTarget() Value
		inspectRecord() ([]string, []Value)
	})
	if !ok {
		return v
	}
	if p := r.primOrigin(); p != nil {
		return p
	}
	if !r.arrayOrigin() {
		return v
	}
	if vt := r.viewTarget(); vt != nil {
		return vt
	}
	_, vals := r.inspectRecord()
	return &Array[Value]{Items: vals}
}

func (c *recordCore) viewTarget() Value {
	if c == nil {
		return nil
	}
	return c.view
}

func (c *recordCore) primOrigin() Value {
	if c == nil {
		return nil
	}
	return c.prim
}

// viewObject is a Record[Value] over o (nil for other element types).
func (*Record[V]) viewObject(o *Object) Value {
	var r any = &Record[Value]{recordCore: recordCore{obj: o}}
	if t, ok := r.(*Record[V]); ok {
		return t
	}
	return nil
}

// viewAny is a Record[Value] viewing any non-primitive JS object (array,
// struct, etc.) without copying its properties (nil for other element types V).
func (*Record[V]) viewAny(v Value) Value {
	var probe any = (*Record[V])(nil)
	if _, ok := probe.(*Record[Value]); !ok {
		return nil
	}
	switch v.(type) {
	case float64, string, bool:
		return nil
	}
	fromArr := IsArray(v)
	var src Value
	if id := ObjectIdentity(v); id != nil {
		src = id
	} else if !fromArr {
		src = v
	}
	return &Record[Value]{recordCore: recordCore{view: v, fromArray: fromArr, src: src}}
}

// hasOwnPropView reports whether v has own property name without considering
// prototype methods (hasDynMethod), matching own-property lookup on Record views.
func hasOwnPropView(v Value, name string) bool {
	switch x := v.(type) {
	case *Object:
		return x.Has(name)
	case recordCoreProvider:
		return x.recCore().has(name)
	case *Error:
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
		if idx, ok := arrayIndex(name); ok && int(idx) < len(x.Data) {
			return true
		}
		_, ok := expandoGet(v, name)
		return ok
	case goArray:
		if idx, ok := arrayIndex(name); ok {
			return arrayHasIndex(x, int(idx))
		}
		_, ok := expandoGet(v, name)
		return ok
	case *MatchArray:
		if name == "index" || name == "input" || name == "groups" {
			return true
		}
		if idx, ok := arrayIndex(name); ok && int(idx) < len(x.Items) {
			return true
		}
		_, ok := expandoGet(v, name)
		return ok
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
	_, ok := expandoGet(v, name)
	return ok
}

type recordView interface{ viewObject(o *Object) Value }

func (c *recordCore) findSmall(k string) int {
	for i := range c.entries {
		if c.entries[i].k == k {
			return i
		}
	}
	return -1
}

func (c *recordCore) promote() {
	if c.index != nil {
		return
	}
	idx := make(map[string]int, len(c.entries)+4)
	for i := range c.entries {
		idx[c.entries[i].k] = i
	}
	c.index = idx
}

func (c *recordCore) getOK(k string) (Value, bool) {
	if c.index != nil {
		if i, ok := c.index[k]; ok {
			return c.entries[i].v, true
		}
		return nil, false
	}
	if i := c.findSmall(k); i >= 0 {
		return c.entries[i].v, true
	}
	return nil, false
}

func (c *recordCore) setKV(k string, v Value) {
	if c.index != nil {
		if i, ok := c.index[k]; ok {
			c.entries[i].v = v
			return
		}
		c.index[k] = len(c.entries)
		c.entries = append(c.entries, recEntry{k: k, v: v})
		return
	}
	if i := c.findSmall(k); i >= 0 {
		c.entries[i].v = v
		return
	}
	if len(c.entries) == recSmallCap {
		c.promote()
		c.index[k] = len(c.entries)
		c.entries = append(c.entries, recEntry{k: k, v: v})
		return
	}
	c.entries = append(c.entries, recEntry{k: k, v: v})
}

func (c *recordCore) deleteKey(k string) {
	if c.index != nil {
		i, ok := c.index[k]
		if !ok {
			return
		}
		delete(c.index, k)
		c.entries[i] = recEntry{}
		c.hasDeleted = true
		return
	}
	if i := c.findSmall(k); i >= 0 {
		copy(c.entries[i:], c.entries[i+1:])
		last := len(c.entries) - 1
		c.entries[last] = recEntry{}
		c.entries = c.entries[:last]
	}
}

func (r *Record[V]) get(k string) V {
	if r.obj != nil {
		v := r.obj.Get(k)
		if x, ok := v.(V); ok {
			return x
		}
		return As[V](v)
	}
	if r.view != nil {
		v := GetProp(r.view, k)
		if x, ok := v.(V); ok {
			return x
		}
		return As[V](v)
	}
	if raw, ok := r.getOK(k); ok {
		if x, ok := raw.(V); ok {
			return x
		}
		return As[V](raw)
	}
	// A member the source holds without listing it (a class
	// prototype's methods are not enumerable).
	if f, ok := r.src.(*Proto); ok {
		if v, ok := f.GetField(k); ok {
			if x, ok := v.(V); ok {
				return x
			}
			return As[V](v)
		}
	}
	var zero V
	return zero
}

func (c *recordCore) has(k string) bool {
	if c.obj != nil {
		return c.obj.Has(k)
	}
	if c.view != nil {
		return hasOwnPropView(c.view, k)
	}
	if c.index != nil {
		_, ok := c.index[k]
		return ok
	}
	return c.findSmall(k) >= 0
}

// NewRecord builds a record from an object literal's keys and values.
func NewRecord[V any](keys []string, values []V) *Record[V] {
	if len(keys) == 0 {
		return &Record[V]{}
	}
	r := &Record[V]{}
	r.entries = make([]recEntry, 0, len(keys))
	if len(keys) > recSmallCap {
		r.index = make(map[string]int, len(keys))
	}
	for i, k := range keys {
		r.setKV(k, values[i])
	}
	return r
}

// Get reads r[k]; a missing key yields the zero value of V.
func (r *Record[V]) Get(k string) V { return r.get(k) }

// Elem reads r[k] where the program tests the result for undefined.
func (r *Record[V]) Elem(k string) Value {
	if r.obj != nil {
		if !r.obj.Has(k) {
			return Undefined
		}
		v := r.obj.Get(k)
		if _, ok := v.(V); !ok {
			v = any(As[V](v))
		}
		if o, ok := v.(optValuer); ok {
			return o.OptValue()
		}
		return v
	}
	if r.view != nil {
		if !hasOwnPropView(r.view, k) {
			return Undefined
		}
		v := GetProp(r.view, k)
		if _, ok := v.(V); !ok {
			v = any(As[V](v))
		}
		if o, ok := v.(optValuer); ok {
			return o.OptValue()
		}
		return v
	}
	raw, ok := r.getOK(k)
	if !ok {
		return Undefined
	}
	if _, ok := raw.(V); !ok {
		raw = any(As[V](raw))
	}
	if o, ok := raw.(optValuer); ok {
		return o.OptValue()
	}
	return raw
}

// Has is the in operator.
func (c *recordCore) Has(k string) bool { return c.has(k) }

// Set writes r[k] = v.
func (r *Record[V]) Set(k string, v V) {
	if r.obj != nil {
		r.obj.Put(k, v)
		return
	}
	if r.view != nil {
		SetProp(r.view, k, v)
		return
	}
	r.setKV(k, v)
}

// Delete is the delete operator.
func (c *recordCore) Delete(k string) bool {
	if c.obj != nil {
		return c.obj.Delete(k)
	}
	if c.view != nil {
		return DeleteProp(c.view, k)
	}
	c.deleteKey(k)
	return true
}

// GetField implements Fields so rt.GetProp reads entries from a typed Record.
func (r *Record[V]) GetField(name string) (Value, bool) {
	if r == nil {
		return Undefined, false
	}
	if r.obj != nil {
		if !r.obj.Has(name) {
			return Undefined, false
		}
		v := r.obj.Get(name)
		if _, ok := v.(V); !ok {
			v = any(As[V](v))
		}
		if o, ok := v.(optValuer); ok {
			return o.OptValue(), true
		}
		return v, true
	}
	if r.view != nil {
		if !hasOwnPropView(r.view, name) {
			return Undefined, false
		}
		v := GetProp(r.view, name)
		if _, ok := v.(V); !ok {
			v = any(As[V](v))
		}
		if o, ok := v.(optValuer); ok {
			return o.OptValue(), true
		}
		return v, true
	}
	raw, ok := r.getOK(name)
	if !ok {
		return Undefined, false
	}
	if _, ok := raw.(V); !ok {
		raw = any(As[V](raw))
	}
	if o, ok := raw.(optValuer); ok {
		return o.OptValue(), true
	}
	return raw, true
}

// SetField implements Fields so rt.SetProp writes entries into a typed Record.
func (r *Record[V]) SetField(name string, v Value) bool {
	if r == nil {
		return false
	}
	if x, ok := v.(V); ok {
		r.Set(name, x)
		return true
	}
	return false
}

func arrayIndex(k string) (uint64, bool) {
	if len(k) == 0 || len(k) > 10 {
		return 0, false
	}
	c0 := k[0]
	if c0 < '0' || c0 > '9' {
		return 0, false
	}
	if c0 == '0' {
		return 0, len(k) == 1
	}
	var n uint64
	for i := 0; i < len(k); i++ {
		c := k[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + uint64(c-'0')
	}
	return n, n < 1<<32-1
}

// keys lists the keys in JavaScript's property order.
func (c *recordCore) keys() []string {
	var ints, rest []string
	add := func(k string) {
		if _, ok := arrayIndex(k); ok {
			ints = append(ints, k)
		} else {
			rest = append(rest, k)
		}
	}
	if c.obj != nil {
		rest = make([]string, 0, len(c.obj.keys))
		for _, k := range c.obj.keys {
			add(k)
		}
	} else if c.view != nil {
		return ObjectKeysAny(c.view)
	} else if len(c.entries) > 0 {
		rest = make([]string, 0, len(c.entries))
		if !c.hasDeleted {
			for i := range c.entries {
				add(c.entries[i].k)
			}
		} else {
			for i := range c.entries {
				k := c.entries[i].k
				if idx, ok := c.index[k]; ok && idx == i {
					add(k)
				}
			}
		}
	}
	if len(ints) == 0 {
		return rest
	}
	sort.Slice(ints, func(i, j int) bool {
		a, _ := arrayIndex(ints[i])
		b, _ := arrayIndex(ints[j])
		return a < b
	})
	return append(ints, rest...)
}

// Keys is Object.keys.
func (c *recordCore) Keys() *Array[string] { return NewArray(c.keys()...) }

// Values is Object.values.
func (r *Record[V]) Values() *Array[V] {
	keys := r.keys()
	out := make([]V, len(keys))
	for i, k := range keys {
		out[i] = r.get(k)
	}
	return &Array[V]{Items: out}
}

// Entries is Object.entries.
func (r *Record[V]) Entries() *Array[*Array[Value]] {
	keys := r.keys()
	out := make([]*Array[Value], len(keys))
	for i, k := range keys {
		out[i] = NewArray[Value](k, r.get(k))
	}
	return &Array[*Array[Value]]{Items: out}
}

func (r *Record[V]) inspectRecord() ([]string, []Value) {
	keys := r.keys()
	values := make([]Value, len(keys))
	for i, k := range keys {
		values[i] = r.get(k)
	}
	return keys, values
}

// JSString is the object's String() form.
func (c *recordCore) JSString() string { return "[object Object]" }

func (r *Record[V]) getIndexDyn(k Value) Value {
	return r.Elem(ToString(k))
}

func (r *Record[V]) setIndexDyn(k Value, val Value) {
	if v, ok := val.(V); ok {
		r.Set(ToString(k), v)
	}
}

// ConvertRecord copies a Record converting its values.
func ConvertRecord[V1, V2 any](r *Record[V1], vc func(V1) V2) *Record[V2] {
	if r == nil {
		return nil
	}
	ks := r.Keys().Items
	vs := make([]V2, len(ks))
	for i, k := range ks {
		vs[i] = vc(r.Get(k))
	}
	return NewRecord[V2](ks, vs)
}
