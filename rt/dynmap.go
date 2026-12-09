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

const mapSmallCap = 3

type deletedMapKeyType struct{}
type strMapKeyType struct{}

var (
	deletedMapKey Value = deletedMapKeyType{}
	strMapKey     Value = strMapKeyType{}
)

type mapEntry struct {
	ks string // set when k == strMapKey (avoids boxing string keys into Value)
	k  Value  // strMapKey for string keys, deletedMapKey when tombstoned, else original key
	v  Value
}

func (e *mapEntry) keyValue() Value {
	if e.k == strMapKey {
		return e.ks
	}
	return e.k
}

type orderedMapCore struct {
	strIndex map[string]int // fast path when all keys are strings (98%+ of JS Maps)
	index    map[any]int    // general key index when any non-string key is inserted
	entries  []mapEntry
	size     int
	inline   [mapSmallCap]mapEntry
}

type mapCoreProvider interface {
	mapCore() *orderedMapCore
}

func (c *orderedMapCore) mapCore() *orderedMapCore { return c }

func (c *orderedMapCore) Size() float64 { return float64(c.size) }

func (c *orderedMapCore) findSmall(k Value) int {
	if len(c.entries) == 0 {
		return -1
	}
	if ks, ok := k.(string); ok {
		for i := range c.entries {
			if c.entries[i].k == strMapKey && c.entries[i].ks == ks {
				return i
			}
		}
		return -1
	}
	mk := mapKey(k)
	for i := range c.entries {
		ek := c.entries[i].k
		if ek != deletedMapKey && ek != strMapKey && mapKey(ek) == mk {
			return i
		}
	}
	return -1
}

func (c *orderedMapCore) promote(allStrings bool) {
	if c.strIndex != nil || c.index != nil {
		return
	}
	n := len(c.entries)
	es := make([]mapEntry, n, n+4)
	copy(es, c.entries)
	clear(c.inline[:])
	c.entries = es
	if allStrings {
		for i := range es {
			if es[i].k != deletedMapKey && es[i].k != strMapKey {
				allStrings = false
				break
			}
		}
	}
	if allStrings {
		idx := make(map[string]int, n+4)
		for i := range es {
			if es[i].k == strMapKey {
				idx[es[i].ks] = i
			}
		}
		c.strIndex = idx
		return
	}
	idx := make(map[any]int, n+4)
	for i := range es {
		if es[i].k == deletedMapKey {
			continue
		}
		if es[i].k == strMapKey {
			idx[es[i].ks] = i
		} else {
			idx[mapKey(es[i].k)] = i
		}
	}
	c.index = idx
}

func (c *orderedMapCore) promoteToAny() {
	if c.index != nil {
		return
	}
	idx := make(map[any]int, len(c.strIndex)+4)
	for k, i := range c.strIndex {
		idx[k] = i
	}
	c.strIndex = nil
	c.index = idx
}

func (c *orderedMapCore) hasKey(k Value) bool {
	if o, ok := k.(optValuer); ok {
		k = o.OptValue()
	}
	if c.strIndex != nil {
		if ks, ok := k.(string); ok {
			_, found := c.strIndex[ks]
			return found
		}
		return false
	}
	if c.index == nil {
		return c.findSmall(k) >= 0
	}
	_, ok := c.index[mapKey(k)]
	return ok
}

func (c *orderedMapCore) getOK(k Value) (Value, bool) {
	if o, ok := k.(optValuer); ok {
		k = o.OptValue()
	}
	if c.strIndex != nil {
		if ks, ok := k.(string); ok {
			if i, found := c.strIndex[ks]; found {
				return c.entries[i].v, true
			}
		}
		return nil, false
	}
	if c.index == nil {
		if i := c.findSmall(k); i >= 0 {
			return c.entries[i].v, true
		}
		return nil, false
	}
	if i, ok := c.index[mapKey(k)]; ok {
		return c.entries[i].v, true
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
	if o, ok := k.(optValuer); ok {
		k = o.OptValue()
	}
	if ks, ok := k.(string); ok {
		c.setStr(ks, v)
		return
	}
	if o, ok := v.(optValuer); ok {
		v = o.OptValue()
	}
	if c.strIndex != nil {
		c.promoteToAny()
	} else if c.index == nil {
		if i := c.findSmall(k); i >= 0 {
			c.entries[i].v = v
			return
		}
		if len(c.entries) < mapSmallCap {
			if c.entries == nil {
				c.entries = c.inline[:0]
			}
			c.entries = append(c.entries, mapEntry{k: k, v: v})
			c.size++
			return
		}
		c.promote(false)
	}
	mk := mapKey(k)
	if i, ok := c.index[mk]; ok {
		c.entries[i].v = v
		return
	}
	c.index[mk] = len(c.entries)
	c.entries = append(c.entries, mapEntry{k: k, v: v})
	c.size++
}

func (c *orderedMapCore) deleteKey(k Value) bool {
	if o, ok := k.(optValuer); ok {
		k = o.OptValue()
	}
	if ks, ok := k.(string); ok {
		return c.deleteStr(ks)
	}
	if c.strIndex != nil {
		return false
	}
	if c.index == nil {
		i := c.findSmall(k)
		if i < 0 {
			return false
		}
		c.entries[i] = mapEntry{k: deletedMapKey}
		c.size--
		return true
	}
	mk := mapKey(k)
	i, ok := c.index[mk]
	if !ok {
		return false
	}
	delete(c.index, mk)
	c.entries[i] = mapEntry{k: deletedMapKey}
	c.size--
	return true
}

func (c *orderedMapCore) Clear() {
	*c = orderedMapCore{}
}

func (c *orderedMapCore) inspectEntries() ([]Value, []Value) {
	if c.size == 0 {
		return nil, nil
	}
	ks := make([]Value, 0, c.size)
	vs := make([]Value, 0, c.size)
	for i := range c.entries {
		if c.entries[i].k != deletedMapKey {
			ks = append(ks, c.entries[i].keyValue())
			vs = append(vs, c.entries[i].v)
		}
	}
	return ks, vs
}

func (c *orderedMapCore) EntriesIter() *Iter[*Array[Value]] {
	var out []*Array[Value]
	if c.size > 0 {
		out = make([]*Array[Value], 0, c.size)
		for i := range c.entries {
			if c.entries[i].k != deletedMapKey {
				out = append(out, NewArray[Value](c.entries[i].keyValue(), c.entries[i].v))
			}
		}
	}
	return &Iter[*Array[Value]]{Items: out}
}

func (c *orderedMapCore) iterValuesDyn() []Value {
	if c.size == 0 {
		return nil
	}
	out := make([]Value, 0, c.size)
	for i := range c.entries {
		if c.entries[i].k != deletedMapKey {
			out = append(out, NewArray[Value](c.entries[i].keyValue(), c.entries[i].v))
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
		for i := 0; i < len(c.entries); i++ {
			if c.entries[i].k != deletedMapKey {
				CallDynamic(fn, c.entries[i].v, c.entries[i].keyValue(), outer)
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

// findStr is the entry index of string key ks, or -1: getOK and hasKey for
// a string key without boxing it (a boxed key escapes through mapKey).
func (c *orderedMapCore) findStr(ks string) int {
	switch {
	case c.strIndex != nil:
		if i, ok := c.strIndex[ks]; ok {
			return i
		}
	case c.index != nil:
		if i, ok := c.index[ks]; ok {
			return i
		}
	default:
		for i := range c.entries {
			if c.entries[i].k == strMapKey && c.entries[i].ks == ks {
				return i
			}
		}
	}
	return -1
}

// setStr sets string key ks to v without boxing ks into Value.
func (c *orderedMapCore) setStr(ks string, v Value) {
	if o, ok := v.(optValuer); ok {
		v = o.OptValue()
	}
	if c.strIndex != nil {
		if i, found := c.strIndex[ks]; found {
			c.entries[i].v = v
			return
		}
		c.strIndex[ks] = len(c.entries)
		c.entries = append(c.entries, mapEntry{ks: ks, k: strMapKey, v: v})
		c.size++
		return
	}
	if c.index == nil {
		for i := range c.entries {
			if c.entries[i].k == strMapKey && c.entries[i].ks == ks {
				c.entries[i].v = v
				return
			}
		}
		if len(c.entries) < mapSmallCap {
			if c.entries == nil {
				c.entries = c.inline[:0]
			}
			c.entries = append(c.entries, mapEntry{ks: ks, k: strMapKey, v: v})
			c.size++
			return
		}
		c.promote(true)
		if c.strIndex != nil {
			c.strIndex[ks] = len(c.entries)
			c.entries = append(c.entries, mapEntry{ks: ks, k: strMapKey, v: v})
			c.size++
			return
		}
	}
	if i, ok := c.index[ks]; ok {
		c.entries[i].v = v
		return
	}
	c.index[ks] = len(c.entries)
	c.entries = append(c.entries, mapEntry{ks: ks, k: strMapKey, v: v})
	c.size++
}

// deleteStr deletes string key ks without boxing ks.
func (c *orderedMapCore) deleteStr(ks string) bool {
	if c.strIndex != nil {
		i, found := c.strIndex[ks]
		if !found {
			return false
		}
		delete(c.strIndex, ks)
		c.entries[i] = mapEntry{k: deletedMapKey}
		c.size--
		return true
	}
	if c.index == nil {
		for i := range c.entries {
			if c.entries[i].k == strMapKey && c.entries[i].ks == ks {
				c.entries[i] = mapEntry{k: deletedMapKey}
				c.size--
				return true
			}
		}
		return false
	}
	i, ok := c.index[ks]
	if !ok {
		return false
	}
	delete(c.index, ks)
	c.entries[i] = mapEntry{k: deletedMapKey}
	c.size--
	return true
}
