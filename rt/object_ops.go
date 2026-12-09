package rt

import (
	"math"
	"reflect"
	"sort"
	"sync"
)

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

// ObjectGetOwnPropertySymbols is Object.getOwnPropertySymbols.
func ObjectGetOwnPropertySymbols(v Value) *Array[Value] {
	out := NewArray[Value]()
	if IsNullish(v) {
		Throw(NewTypeError("Cannot convert undefined or null to object"))
	}
	if o, ok := v.(*Object); ok {
		if o.syms != nil {
			for _, p := range *o.syms {
				out.Push(p.sym)
			}
		}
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

// ObjectFromEntries implements Object.fromEntries(iterable).
func ObjectFromEntries(entries Value) *Object {
	out := NewObject()
	for _, entry := range IterValues(entries) {
		pair := IterValues(entry)
		if len(pair) >= 2 {
			out.Put(ToString(pair[0]), pair[1])
		} else if len(pair) == 1 {
			out.Put(ToString(pair[0]), Undefined)
		}
	}
	return out
}

// ObjectHasOwn implements Object.hasOwn(obj, prop).
func ObjectHasOwn(obj Value, prop Value) bool {
	if IsNullish(obj) {
		return false
	}
	return HasProp(obj, ToString(prop))
}

// ObjectIs implements Object.is(a, b) (SameValue).
func ObjectIs(a, b Value) bool {
	if af, ok1 := a.(float64); ok1 {
		if bf, ok2 := b.(float64); ok2 {
			if math.IsNaN(af) && math.IsNaN(bf) {
				return true
			}
			if af == 0 && bf == 0 {
				return math.Signbit(af) == math.Signbit(bf)
			}
			return af == bf
		}
		return false
	}
	return StrictEquals(a, b)
}

// ObjectDefineProperty implements Object.defineProperty(target, prop, descriptor).
func ObjectDefineProperty(target Value, prop Value, desc Value) Value {
	if IsNullish(desc) {
		return target
	}
	k := ToString(prop)
	if HasProp(desc, "value") {
		SetProp(target, k, GetProp(desc, "value"))
		return target
	}
	if o, ok := target.(*Object); ok && (HasProp(desc, "get") || HasProp(desc, "set")) {
		var getFn func() Value
		var setFn func(Value)
		if g := GetProp(desc, "get"); !IsNullish(g) {
			getFn = func() Value { return CallDynamic(g) }
		}
		if s := GetProp(desc, "set"); !IsNullish(s) {
			setFn = func(v Value) { CallDynamic(s, v) }
		}
		o.DefineAccessor(k, getFn, setFn)
	}
	return target
}

var typeProtos sync.Map

func typeProto(t reflect.Type) *Object {
	if p, ok := typeProtos.Load(t); ok {
		return p.(*Object)
	}
	p, _ := typeProtos.LoadOrStore(t, NewObject())
	return p.(*Object)
}

// ObjectGetPrototypeOf implements Object.getPrototypeOf(v).
func ObjectGetPrototypeOf(v Value) Value {
	if IsNullish(v) {
		return Null
	}
	switch x := v.(type) {
	case *Object:
		if x == ObjectPrototype {
			return Null
		}
		return ObjectPrototype
	case *Bytes, *Date, *RegExp, *Error, *AbortSignal, *AbortController:
		return typeProto(reflect.TypeOf(v))
	}
	if _, ok := v.(goArray); ok {
		return ArrayPrototype
	}
	if _, ok := v.(*MatchArray); ok {
		return ArrayPrototype
	}
	if _, ok := v.(Methods); ok {
		return typeProto(reflect.TypeOf(v))
	}
	if _, ok := v.(mapCoreProvider); ok {
		return typeProto(reflect.TypeOf(v))
	}
	if _, ok := v.(setCoreProvider); ok {
		return typeProto(reflect.TypeOf(v))
	}
	if rv := reflect.ValueOf(v); rv.Kind() == reflect.Pointer && !rv.IsNil() && rv.Elem().Kind() == reflect.Struct {
		return ObjectPrototype
	}
	return Null
}

// ObjectDefineProperties implements Object.defineProperties(obj, props).
func ObjectDefineProperties(target Value, props Value) Value {
	for _, k := range ObjectKeysAny(props) {
		ObjectDefineProperty(target, k, GetProp(props, k))
	}
	return target
}

// ObjectIsFrozen implements Object.isFrozen(obj).
func ObjectIsFrozen(v Value) bool { return false }

// ObjectGetOwnPropertyDescriptor is Object.getOwnPropertyDescriptor(v, key):
// preserves accessor descriptors on *Object without invoking their getters,
// returns a data descriptor otherwise, or undefined when v has no such property.
func ObjectGetOwnPropertyDescriptor(v Value, key Value) Value {
	k := ToString(key)
	if IsNullish(v) || !HasProp(v, k) {
		return Undefined
	}
	if o, ok := v.(*Object); ok {
		if raw, exists := o.Slot(k); exists {
			if acc, isAcc := raw.(*accessorProp); isAcc && !acc.isVar {
				var getV Value = Undefined
				var setV Value = Undefined
				if acc.get != nil {
					getV = func(...Value) Value { return acc.get() }
				}
				if acc.set != nil {
					setV = func(args ...Value) Value {
						var arg Value = Undefined
						if len(args) > 0 {
							arg = args[0]
						}
						acc.set(arg)
						return Undefined
					}
				}
				return NewObject("get", getV, "set", setV, "enumerable", true, "configurable", true)
			}
		}
	}
	return NewObject("value", GetProp(v, k), "writable", true, "enumerable", true, "configurable", true)
}

func ObjectGetOwnPropertyDescriptors(v Value) *Object {
	out := NewObject()
	for _, k := range ObjectKeysAny(v) {
		out.Put(k, ObjectGetOwnPropertyDescriptor(v, k))
	}
	return out
}

// ObjectKeysAny returns own keys of any JS object/record/array/struct for for..in.
func ObjectKeysAny(v Value) []string {
	if IsNullish(v) {
		return nil
	}
	switch x := v.(type) {
	case *Object:
		return x.Keys().Items
	case interface{ inspectRecord() ([]string, []Value) }:
		ks, _ := x.inspectRecord()
		return ks
	case Inspectable:
		_, ks, _ := x.InspectFields()
		return ks
	case Ordered:
		_, ks, _ := structInspect(x)
		return ks
	case goArray:
		ks := arrayOwnIndexKeys(x)
		// Then the properties added to the array (arr.pos = 1).
		return append(ks, expandoKeys(x)...)
	case *MatchArray:
		n := len(x.Items)
		ks := make([]string, n)
		for i := 0; i < n; i++ {
			ks[i] = NumberToString(float64(i))
		}
		return append(ks, expandoKeys(x)...)
	case *Bytes:
		n := len(x.Data)
		ks := make([]string, n)
		for i := 0; i < n; i++ {
			ks[i] = NumberToString(float64(i))
		}
		return ks
	case string:
		n := int(StrLen(x))
		ks := make([]string, n)
		for i := 0; i < n; i++ {
			ks[i] = NumberToString(float64(i))
		}
		return ks
	}
	return nil
}
