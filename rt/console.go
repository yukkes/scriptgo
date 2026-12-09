package rt

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
)

const objSmallCap = 4

// Object is a plain JavaScript object held dynamically: own string-keyed
// properties in insertion order. Up to objSmallCap enumerable properties are
// stored inline in inK/inV with props == nil, avoiding a Go map allocation
// for the small objects (and X_rest bags) that dominate JS programs.
type Object struct {
	// keys are the string keys in JavaScript's enumeration order: array
	// indexes ("0", "7") first, ascending, then the others as added.
	// When props == nil, keys aliases inK[:len(keys)] and values live in inV.
	keys  []string
	props map[string]Value
	// syms are the symbol-keyed properties, in order (not in keys: they
	// are not in Object.keys, for...in or JSON). Allocated lazily since most
	// objects never hold symbol properties.
	syms *[]symProp
	// nIdx is how many of keys are array indexes (they lead).
	nIdx         int32
	constructing bool // true while Construct is running a constructor on this object
	discarded    bool // set by IsNewTarget when a struct constructor replaces this object
	inK          [objSmallCap]string
	inV          [objSmallCap]Value
}

type symProp struct {
	sym *Symbol
	v   Value
}

func (o *Object) symIndex(s *Symbol) int {
	if o.syms == nil {
		return -1
	}
	for i, p := range *o.syms {
		if p.sym == s {
			return i
		}
	}
	return -1
}

// SymGet reads the property keyed by the symbol s.
func (o *Object) SymGet(s *Symbol) (Value, bool) {
	if i := o.symIndex(s); i >= 0 {
		return (*o.syms)[i].v, true
	}
	return Undefined, false
}

// SymSet writes the property keyed by the symbol s.
func (o *Object) SymSet(s *Symbol, v Value) {
	if i := o.symIndex(s); i >= 0 {
		(*o.syms)[i].v = v
		return
	}
	if o.syms == nil {
		sp := []symProp{{s, v}}
		o.syms = &sp
		return
	}
	*o.syms = append(*o.syms, symProp{s, v})
}

// NewObject builds an object from alternating keys and values.
func NewObject(kv ...Value) *Object {
	o := &Object{}
	nPairs := len(kv) / 2
	if nPairs > objSmallCap {
		o.props = make(map[string]Value, nPairs)
		o.keys = make([]string, 0, nPairs)
	} else {
		o.keys = o.inK[:0]
	}
	for i := 0; i+1 < len(kv); i += 2 {
		if k, ok := kv[i].(string); ok {
			o.Put(k, kv[i+1])
		} else if sym, ok := kv[i].(*Symbol); ok {
			// (a computed key that is a symbol: {[tag]: v})
			o.SymSet(sym, kv[i+1])
		} else {
			o.Put(ToString(kv[i]), kv[i+1])
		}
	}
	return o
}

// promote switches o from inline small-object storage to a Go map.
func (o *Object) promote() {
	if o.props != nil {
		return
	}
	n := len(o.keys)
	m := make(map[string]Value, n+4)
	ks := make([]string, n, n+4)
	for i := 0; i < n; i++ {
		k := o.keys[i]
		ks[i] = k
		m[k] = o.inV[i]
	}
	clear(o.inK[:])
	clear(o.inV[:])
	o.keys = ks
	o.props = m
}

func (o *Object) putSmallNew(k string, v Value) {
	if len(o.keys) >= objSmallCap {
		o.promote()
		o.addKey(k)
		o.props[k] = v
		return
	}
	if o.keys == nil {
		o.keys = o.inK[:0]
	}
	oldLen := len(o.keys)
	at := o.addKeyAt(k)
	if at < oldLen {
		copy(o.inV[at+1:oldLen+1], o.inV[at:oldLen])
	}
	o.inV[at] = v
}

// accessorProp is an accessor property (get/set in an object literal).
type accessorProp struct {
	get   func() Value
	set   func(Value)
	isVar bool // Go-backed data property (e.g. process.platform): exposes {value} descriptor
}

// Get reads a property; a missing one is undefined. An accessor property
// calls its getter.
func (o *Object) Get(k string) Value {
	if o.props == nil {
		for i, key := range o.keys {
			if key == k {
				v := o.inV[i]
				if a, ok := v.(*accessorProp); ok {
					if a.get == nil {
						return Undefined
					}
					return a.get()
				}
				return v
			}
		}
		return Undefined
	}
	if v, ok := o.props[k]; ok {
		if a, ok := v.(*accessorProp); ok {
			if a.get == nil {
				return Undefined
			}
			return a.get()
		}
		return v
	}
	return Undefined
}

// getOK reads an own property in a single lookup, reporting whether it exists.
func (o *Object) getOK(k string) (Value, bool) {
	if o.props == nil {
		for i, key := range o.keys {
			if key == k {
				v := o.inV[i]
				if a, ok := v.(*accessorProp); ok {
					if a.get == nil {
						return Undefined, true
					}
					return a.get(), true
				}
				return v, true
			}
		}
		return nil, false
	}
	if v, ok := o.props[k]; ok {
		if a, ok := v.(*accessorProp); ok {
			if a.get == nil {
				return Undefined, true
			}
			return a.get(), true
		}
		return v, true
	}
	return nil, false
}

// Put writes a property. An accessor property calls its setter.
func (o *Object) Put(k string, v Value) {
	if o.props == nil {
		for i, key := range o.keys {
			if key == k {
				if a, isAcc := o.inV[i].(*accessorProp); isAcc {
					if a.set != nil {
						a.set(v)
					}
					return
				}
				o.inV[i] = v
				return
			}
		}
		o.putSmallNew(k, v)
		return
	}
	old, ok := o.props[k]
	if !ok {
		o.addKey(k)
	} else if a, isAcc := old.(*accessorProp); isAcc {
		if a.set != nil {
			a.set(v)
		}
		return
	}
	o.props[k] = v
}

// DefineAccessor defines an accessor property: get and/or set may be nil.
func (o *Object) DefineAccessor(k string, get func() Value, set func(Value)) *Object {
	if o.props == nil {
		for i, key := range o.keys {
			if key == k {
				if a, isAcc := o.inV[i].(*accessorProp); isAcc {
					if get != nil {
						a.get = get
					}
					if set != nil {
						a.set = set
					}
					return o
				}
				o.inV[i] = &accessorProp{get: get, set: set}
				return o
			}
		}
		o.putSmallNew(k, &accessorProp{get: get, set: set})
		return o
	}
	if old, ok := o.props[k]; ok {
		if a, isAcc := old.(*accessorProp); isAcc {
			if get != nil {
				a.get = get
			}
			if set != nil {
				a.set = set
			}
			return o
		}
	} else {
		o.addKey(k)
	}
	o.props[k] = &accessorProp{get: get, set: set}
	return o
}

// DefineVar defines a Go-backed data property (like process.platform): reads and
// writes go through get/set, while Object.getOwnPropertyDescriptor sees a data descriptor.
func (o *Object) DefineVar(k string, get func() Value, set func(Value)) *Object {
	if o.props == nil {
		for i, key := range o.keys {
			if key == k {
				o.inV[i] = &accessorProp{get: get, set: set, isVar: true}
				return o
			}
		}
		o.putSmallNew(k, &accessorProp{get: get, set: set, isVar: true})
		return o
	}
	if _, ok := o.props[k]; !ok {
		o.addKey(k)
	}
	o.props[k] = &accessorProp{get: get, set: set, isVar: true}
	return o
}

// addKey records new key k in enumeration order.
func (o *Object) addKey(k string) { _ = o.addKeyAt(k) }

func (o *Object) addKeyAt(k string) int {
	idx, ok := arrayIndex(k)
	if !ok {
		at := len(o.keys)
		o.keys = append(o.keys, k)
		return at
	}
	// Ascending insertion (the usual case) lands right after the last index.
	at := int(o.nIdx)
	if at > 0 {
		if last, _ := arrayIndex(o.keys[at-1]); last > idx {
			at = sort.Search(int(o.nIdx), func(i int) bool {
				v, _ := arrayIndex(o.keys[i])
				return v > idx
			})
		}
	}
	o.keys = append(o.keys, "")
	copy(o.keys[at+1:], o.keys[at:])
	o.keys[at] = k
	o.nIdx++
	return at
}

func (o *Object) removeKeyAt(i int) {
	if i < int(o.nIdx) {
		o.nIdx--
	}
	o.keys = append(o.keys[:i], o.keys[i+1:]...)
}

// Has reports whether k is an own property.
func (o *Object) Has(k string) bool {
	if o.props == nil {
		for _, key := range o.keys {
			if key == k {
				return true
			}
		}
		return false
	}
	_, ok := o.props[k]
	return ok
}

// DefineHidden sets a non-enumerable data property: readable by name and
// `in`, but left out of keys, spread, JSON and inspection (a property in
// props that is not in keys).
func (o *Object) DefineHidden(k string, v Value) {
	o.promote()
	if _, ok := o.props[k]; ok {
		for i, key := range o.keys {
			if key == k {
				o.removeKeyAt(i)
				break
			}
		}
	}
	o.props[k] = v
}

// Delete removes a property.
func (o *Object) Delete(k string) bool {
	if o.props == nil {
		for i, key := range o.keys {
			if key == k {
				last := len(o.keys) - 1
				o.removeKeyAt(i)
				copy(o.inV[i:last], o.inV[i+1:last+1])
				o.inV[last] = nil
				o.inK[last] = ""
				return true
			}
		}
		return true
	}
	if _, ok := o.props[k]; !ok {
		return true
	}
	delete(o.props, k)
	for i, key := range o.keys {
		if key == k {
			o.removeKeyAt(i)
			break
		}
	}
	return true
}

// Keys is Object.keys.
func (o *Object) Keys() *Array[string] { return NewArray(append([]string(nil), o.keys...)...) }

// Inspectable is implemented by generated class structs so console.log can
// print them as Node does: the class name, then the own fields in order.
type Inspectable interface {
	InspectFields() (className string, names []string, values []Value)
}

type mapLike interface{ inspectEntries() ([]Value, []Value) }

// Log is console.log.
func Log(args ...Value) {
	if consoleObj != nil && consoleHook("log", args) {
		return
	}
	logTo(os.Stdout, args)
}

func logTo(w *os.File, args []Value) {
	parts := make([]string, len(args))
	for i, a := range args {
		if s, ok := a.(string); ok {
			parts[i] = s
		} else {
			parts[i] = Inspect(a)
		}
	}
	fmt.Fprintln(w, UTF8(strings.Join(parts, " ")))
}

// ErrorLog is console.error.
func ErrorLog(args ...Value) {
	if consoleObj != nil && consoleHook("error", args) {
		return
	}
	logTo(os.Stderr, args)
}

// WarnLog is console.warn.
func WarnLog(args ...Value) {
	if consoleObj != nil && consoleHook("warn", args) {
		return
	}
	logTo(os.Stderr, args)
}

// InfoLog is console.info.
func InfoLog(args ...Value) {
	if consoleObj != nil && consoleHook("info", args) {
		return
	}
	logTo(os.Stdout, args)
}

// DebugLog is console.debug.
func DebugLog(args ...Value) {
	if consoleObj != nil && consoleHook("debug", args) {
		return
	}
	logTo(os.Stdout, args)
}

// consoleFn is a console method as the console object first holds it.
type consoleFn func(args ...Value)

// consoleObj is the console object, made when a program uses console as a
// value (vi.spyOn(console, "error")); console calls go through a method
// the program replaced on it.
var consoleObj *Object

// ConsoleObject is console used as a value.
func ConsoleObject() *Object {
	if consoleObj == nil {
		out := consoleFn(func(args ...Value) { logTo(os.Stdout, args) })
		errOut := consoleFn(func(args ...Value) { logTo(os.Stderr, args) })
		consoleObj = NewObject("log", out, "info", out, "debug", out, "error", errOut, "warn", errOut)
	}
	return consoleObj
}

func consoleHook(name string, args []Value) bool {
	f := consoleObj.Get(name)
	if _, ok := f.(consoleFn); ok || TypeOf(f) != "function" {
		return false
	}
	CallDynamic(f, args...)
	return true
}

var identifier = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)

// Inspect is util.inspect for the values this runtime holds, without line
// breaking: it covers the output of short values exactly.
func Inspect(v Value) string { return inspect(v, 0) }

func inspect(v Value, depth int) string {
	v = asArrayView(unwrapOpt(v))
	if isNilPointer(v) {
		// A typed nil pointer: a missing object.
		return "undefined"
	}
	switch x := v.(type) {
	case string:
		if depth == 0 {
			return x
		}
		return quoteInspect(x)
	case nil, UndefinedType, NullType, bool, float64:
		return ToString(v)
	case Func, *CtorFunc:
		return "[Function (anonymous)]"
	case *Error:
		return x.JSString()
	case *Symbol:
		return x.JSString()
	case *Date:
		// util.inspect shows a date as its ISO string.
		if x.bad {
			return invalidDate
		}
		return x.ToISOString()
	case *BigInt:
		return x.V.String() + "n"
	case *Wrapper:
		kind := map[string]string{"string": "String", "number": "Number", "boolean": "Boolean", "bigint": "BigInt", "symbol": "Symbol"}[TypeOf(x.V)]
		return "[" + kind + ": " + inspect(x.V, 1) + "]"
	case *Bytes:
		return x.InspectBytes()
	case goArray, *MatchArray:
		if ga, ok := x.(goArray); ok && !isNilPointer(x) {
			if s, ok := inspectArrayWithHoles(ga, depth); ok {
				return s
			}
		}
		items, _ := asArrayValues(x)
		if len(items) == 0 {
			return "[]"
		}
		if depth > 2 {
			return "[Array]"
		}
		parts := make([]string, len(items))
		for i, it := range items {
			parts[i] = inspect(it, depth+1)
		}
		return "[ " + strings.Join(parts, ", ") + " ]"
	case interface{ inspectSet() []Value }:
		items := x.inspectSet()
		if len(items) == 0 {
			return "Set(0) {}"
		}
		parts := make([]string, len(items))
		for i, it := range items {
			parts[i] = inspect(it, depth+1)
		}
		return fmt.Sprintf("Set(%d) { %s }", len(items), strings.Join(parts, ", "))
	case mapLike:
		ks, vs := x.inspectEntries()
		if len(ks) == 0 {
			return "Map(0) {}"
		}
		parts := make([]string, len(ks))
		for i := range ks {
			parts[i] = inspect(ks[i], depth+1) + " => " + inspect(vs[i], depth+1)
		}
		return fmt.Sprintf("Map(%d) { %s }", len(ks), strings.Join(parts, ", "))
	case *Object:
		if x.syms != nil && len(*x.syms) > 0 {
			syms := *x.syms
			keys := append([]string(nil), x.keys...)
			for _, p := range syms {
				keys = append(keys, "\x00"+p.sym.JSString())
			}
			n := len(x.keys)
			return inspectFields("", keys, func(i int) Value {
				if i >= n {
					return syms[i-n].v
				}
				return x.Get(x.keys[i])
			}, depth)
		}
		return inspectFields("", x.keys, func(i int) Value { return x.Get(x.keys[i]) }, depth)
	case interface{ inspectRecord() ([]string, []Value) }:
		keys, values := x.inspectRecord()
		return inspectFields("", keys, func(i int) Value { return values[i] }, depth)
	case Inspectable:
		name, names, values := x.InspectFields()
		return inspectFields(name, names, func(i int) Value { return values[i] }, depth)
	case Ordered:
		name, names, values := structInspect(x)
		return inspectFields(name, names, func(i int) Value { return values[i] }, depth)
	}
	return ToString(v)
}

func inspectFields(name string, keys []string, at func(int) Value, depth int) string {
	prefix := ""
	if name != "" {
		prefix = name + " "
	}
	if len(keys) == 0 {
		return prefix + "{}"
	}
	if depth > 2 {
		if name != "" {
			return "[" + name + "]"
		}
		return "[Object]"
	}
	parts := make([]string, len(keys))
	for i, k := range keys {
		key := k
		if strings.HasPrefix(k, "\x00") {
			// (a symbol key, shown as Symbol(desc))
			key = k[1:]
		} else if !identifier.MatchString(k) {
			key = "'" + k + "'"
		}
		parts[i] = key + ": " + inspect(at(i), depth+1)
	}
	return prefix + "{ " + strings.Join(parts, ", ") + " }"
}

// Slot is k's own property as stored, a value or an accessor, so that code
// replacing it for a while (vi.spyOn) can put it back with SetSlot.
func (o *Object) Slot(k string) (slot Value, had bool) {
	if o.props == nil {
		for i, key := range o.keys {
			if key == k {
				return o.inV[i], true
			}
		}
		return nil, false
	}
	slot, had = o.props[k]
	return slot, had
}

// SetSlot puts back what Slot returned; a property that was not there is
// deleted.
func (o *Object) SetSlot(k string, slot Value, had bool) {
	if !had {
		o.Delete(k)
		return
	}
	if o.props == nil {
		for i, key := range o.keys {
			if key == k {
				o.inV[i] = slot
				return
			}
		}
		o.putSmallNew(k, slot)
		return
	}
	if _, ok := o.props[k]; !ok {
		o.addKey(k)
	}
	o.props[k] = slot
}

// SlotValue reads a property slot from Slot: an accessor's getter result,
// or the value.
func SlotValue(slot Value) Value {
	if a, ok := slot.(*accessorProp); ok {
		if a.get == nil {
			return Undefined
		}
		return a.get()
	}
	if slot == nil {
		return Undefined
	}
	return slot
}

// IsAccessorSlot reports whether a slot from Slot is an accessor property.
func IsAccessorSlot(slot Value) bool {
	_, ok := slot.(*accessorProp)
	return ok
}

// CloneSlot copies a slot from Slot, so changing the copy's accessor leaves
// the original as it was.
func CloneSlot(slot Value) Value {
	if a, ok := slot.(*accessorProp); ok {
		c := *a
		return &c
	}
	return slot
}

// quoteInspect quotes a string as util.inspect does: single quotes, or
// double quotes or backticks to avoid escaping a quote, with control
// characters escaped.
func quoteInspect(x string) string {
	quote := byte('\'')
	if strings.IndexByte(x, '\'') >= 0 {
		if strings.IndexByte(x, '"') < 0 {
			quote = '"'
		} else if strings.IndexByte(x, '`') < 0 && !strings.Contains(x, "${") {
			quote = '`'
		}
	}
	var b strings.Builder
	b.WriteByte(quote)
	for i := 0; i < len(x); i++ {
		c := x[i]
		switch {
		case c == quote || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\t':
			b.WriteString(`\t`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == '\b':
			b.WriteString(`\b`)
		case c == '\f':
			b.WriteString(`\f`)
		case c < 0x20 || c == 0x7f:
			fmt.Fprintf(&b, `\x%02X`, c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte(quote)
	return b.String()
}

// With sets property k to v and returns o (for building an object in one
// expression).
func (o *Object) With(k string, v Value) *Object {
	o.Put(k, v)
	return o
}
