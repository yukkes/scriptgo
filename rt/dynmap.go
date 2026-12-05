package rt

import (
	"reflect"
	"unsafe"
)

// Dynamic access and shared non-generic storage for Map and Set values.
// Putting the core storage and dynamic methods on non-generic types avoids
// monomorphizing them for every (K, V) instantiation.

func argOr(args []Value, i int) Value {
	if i < len(args) {
		return args[i]
	}
	return Undefined
}

type orderedMapCore struct {
	index map[any]int
	keys  []Value
	vals  []Value
	live  []bool
	size  int
}

type mapCoreProvider interface {
	mapCore() *orderedMapCore
}

func (c *orderedMapCore) mapCore() *orderedMapCore { return c }

func (c *orderedMapCore) Size() float64 { return float64(c.size) }

func (c *orderedMapCore) hasKey(k Value) bool {
	if c.index == nil {
		return false
	}
	_, ok := c.index[mapKey(k)]
	return ok
}

func (c *orderedMapCore) getOK(k Value) (Value, bool) {
	if c.index == nil {
		return nil, false
	}
	if i, ok := c.index[mapKey(k)]; ok {
		return c.vals[i], true
	}
	return nil, false
}

func (c *orderedMapCore) getValue(k Value) Value {
	if v, ok := c.getOK(k); ok {
		return v
	}
	return Undefined
}

func (c *orderedMapCore) setKV(k Value, v Value) {
	if c.index == nil {
		c.index = map[any]int{}
	}
	mk := mapKey(k)
	if i, ok := c.index[mk]; ok {
		c.vals[i] = v
		return
	}
	c.index[mk] = len(c.keys)
	c.keys = append(c.keys, k)
	c.vals = append(c.vals, v)
	c.live = append(c.live, true)
	c.size++
}

func (c *orderedMapCore) deleteKey(k Value) bool {
	if c.index == nil {
		return false
	}
	mk := mapKey(k)
	i, ok := c.index[mk]
	if !ok {
		return false
	}
	delete(c.index, mk)
	c.live[i] = false
	c.vals[i] = nil
	c.size--
	return true
}

func (c *orderedMapCore) Clear() {
	*c = orderedMapCore{index: map[any]int{}}
}

func (c *orderedMapCore) inspectEntries() ([]Value, []Value) {
	var ks, vs []Value
	for i := 0; i < len(c.keys); i++ {
		if c.live[i] {
			ks = append(ks, c.keys[i])
			vs = append(vs, c.vals[i])
		}
	}
	return ks, vs
}

func (c *orderedMapCore) EntriesIter() *Iter[*Array[Value]] {
	var out []*Array[Value]
	for i := 0; i < len(c.keys); i++ {
		if c.live[i] {
			out = append(out, NewArray[Value](c.keys[i], c.vals[i]))
		}
	}
	return &Iter[*Array[Value]]{Items: out}
}

func (c *orderedMapCore) iterValuesDyn() []Value {
	var out []Value
	for i := 0; i < len(c.keys); i++ {
		if c.live[i] {
			out = append(out, NewArray[Value](c.keys[i], c.vals[i]))
		}
	}
	return out
}

func (c *orderedMapCore) GetField(name string) (Value, bool) {
	if name == "size" {
		return c.Size(), true
	}
	return nil, false
}

func (c *orderedMapCore) SetField(string, Value) bool { return false }

var mapMethods = map[string]bool{
	"get": true, "set": true, "has": true, "delete": true, "clear": true,
	"keys": true, "values": true, "entries": true, "forEach": true,
}

//go:noinline
func mapCallMethod(outer Value, c *orderedMapCore, name string, args []Value) (Value, bool) {
	switch name {
	case "get":
		return c.getValue(argOr(args, 0)), true
	case "set":
		c.setKV(argOr(args, 0), argOr(args, 1))
		return outer, true
	case "has":
		return c.hasKey(argOr(args, 0)), true
	case "delete":
		return c.deleteKey(argOr(args, 0)), true
	case "clear":
		c.Clear()
		return Undefined, true
	case "keys":
		ks, _ := c.inspectEntries()
		return &Iter[Value]{Items: ks}, true
	case "values":
		_, vs := c.inspectEntries()
		return &Iter[Value]{Items: vs}, true
	case "entries":
		return c.EntriesIter(), true
	case "forEach":
		fn := argOr(args, 0)
		for i := 0; i < len(c.keys); i++ {
			if c.live[i] {
				CallDynamic(fn, c.vals[i], c.keys[i], outer)
			}
		}
		return Undefined, true
	}
	return nil, false
}

type orderedSetCore struct {
	m orderedMapCore
}

type setCoreProvider interface {
	setCore() *orderedSetCore
}

func (s *orderedSetCore) setCore() *orderedSetCore { return s }

func (s *orderedSetCore) Size() float64 { return s.m.Size() }

func (s *orderedSetCore) Clear() { s.m.Clear() }

func (s *orderedSetCore) inspectSet() []Value {
	ks, _ := s.m.inspectEntries()
	return ks
}

func (s *orderedSetCore) iterValuesDyn() []Value { return s.inspectSet() }

func (s *orderedSetCore) GetField(name string) (Value, bool) {
	if name == "size" {
		return s.m.Size(), true
	}
	return nil, false
}

func (s *orderedSetCore) SetField(string, Value) bool { return false }

var setMethods = map[string]bool{
	"add": true, "has": true, "delete": true, "clear": true,
	"keys": true, "values": true, "entries": true, "forEach": true,
}

//go:noinline
func setCallMethod(outer Value, s *orderedSetCore, name string, args []Value) (Value, bool) {
	switch name {
	case "add":
		s.m.setKV(argOr(args, 0), struct{}{})
		return outer, true
	case "has":
		return s.m.hasKey(argOr(args, 0)), true
	case "delete":
		return s.m.deleteKey(argOr(args, 0)), true
	case "clear":
		s.m.Clear()
		return Undefined, true
	case "keys", "values":
		return &Iter[Value]{Items: s.inspectSet()}, true
	case "entries":
		vals := s.inspectSet()
		out := make([]*Array[Value], len(vals))
		for i, v := range vals {
			out[i] = NewArray[Value](v, v)
		}
		return &Iter[*Array[Value]]{Items: out}, true
	case "forEach":
		fn := argOr(args, 0)
		for _, v := range s.inspectSet() {
			CallDynamic(fn, v, v, outer)
		}
		return Undefined, true
	}
	return nil, false
}

// viewCollection sees a Map or Set as another instantiation of its Go type
// (a Map<string, string> where a Map<string, number | string> is wanted):
// the instantiations share one storage layout, so the view is the same
// object, not a copy. Typed reads convert each value (OrderedMap.Get).
func viewCollection(v Value, target reflect.Type) (reflect.Value, bool) {
	if target.Kind() != reflect.Pointer {
		return reflect.Value{}, false
	}
	switch zero := reflect.Zero(target).Interface().(type) {
	case mapCoreProvider:
		_ = zero
		if mp, ok := v.(mapCoreProvider); ok && !isNilPointer(v) {
			return reflect.NewAt(target.Elem(), unsafe.Pointer(mp.mapCore())), true
		}
	case setCoreProvider:
		if sp, ok := v.(setCoreProvider); ok && !isNilPointer(v) {
			return reflect.NewAt(target.Elem(), unsafe.Pointer(sp.setCore())), true
		}
	}
	return reflect.Value{}, false
}
