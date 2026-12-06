package rt

import (
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
)

// A JavaScript object lists its properties in insertion order. A generated
// struct lists its fields in one fixed order: the order of the object
// literal that builds its type (gen/emit), which is the insertion order of
// most objects of that type. An object whose properties were added in
// another order (by a spread, a later assignment, JSON.parse, an object
// literal written in another order) records it in its X_keys field, and
// InspectFields, which keys, entries, spread, JSON and inspection read,
// lists the properties in that order.

// Keys is an immutable property order. Objects share one Keys until one of
// them adds a property, which builds a new one.
type Keys struct {
	names []string
	fresh bool // the object is being constructed (KeyFresh): names grows in place
}

// FieldOrder is the field order of a struct type. Generated code declares
// it as static data (Names separated by NUL) and it is indexed on first use.
type FieldOrder struct {
	Names string
	Opts  string // '1' at index i when declared field i is optional ('2': an rt.Value field whose undefined is present); "" if none
	once  sync.Once
	names []string
	index map[string]int
	pres  atomic.Pointer[presTable] // field presence by offset (fieldpresence.go)
}

// NewFieldOrder builds the field order of a struct type.
func NewFieldOrder(names ...string) *FieldOrder {
	return &FieldOrder{Names: strings.Join(names, "\x00")}
}

func (f *FieldOrder) init() *FieldOrder {
	f.once.Do(func() {
		if f.Names != "" {
			f.names = strings.Split(f.Names, "\x00")
		}
		f.index = make(map[string]int, len(f.names))
		for i, n := range f.names {
			f.index[n] = i
		}
	})
	return f
}

// Ordered is a generated data struct: XKeys gives its key-order record and its
// type's field order.
type Ordered interface {
	XKeys() (**Keys, *FieldOrder)
}

func (k *Keys) has(name string) bool {
	for _, n := range k.names {
		if n == name {
			return true
		}
	}
	return false
}

// normalKeys is names as a Keys, or nil when they are in field order (the
// undeclared ones last), which needs no record.
func normalKeys(names []string, decl *FieldOrder) *Keys {
	return normalKeysCopy(names, decl, true)
}

func normalKeysCopy(names []string, decl *FieldOrder, clone bool) *Keys {
	decl.init()
	last := -1
	for _, n := range names {
		i, ok := decl.index[n]
		if !ok {
			i = len(decl.names)
		}
		if i < last {
			if clone {
				names = append([]string(nil), names...)
			}
			return &Keys{names: names}
		}
		last = i
	}
	return nil
}

func presentKeys(s Value) []string {
	if ins, ok := s.(Inspectable); ok {
		_, names, _ := ins.InspectFields()
		return names
	}
	if ord, ok := s.(Ordered); ok {
		_, names, _ := structInspect(ord)
		return names
	}
	return nil
}

// KeyTouch is called before property name of s is assigned: a property the
// object does not have yet goes after all those it has.
//
//go:noinline
func KeyTouch(s Ordered, name string) {
	keys, decl := s.XKeys()
	if *keys != nil && (*keys).has(name) {
		return
	}
	if k := *keys; k != nil && k.fresh {
		k.names = append(k.names, name)
		return
	}
	if *keys == nil && keyTouchInOrder(s, decl, name) {
		return
	}
	present := presentNames(s)
	for _, p := range present {
		if p == name {
			return
		}
	}
	*keys = normalKeysCopy(append(present, name), decl, false)
}

// presentNames is presentKeys without the values: the own property names of
// s in order.
func presentNames(s Ordered) []string {
	if _, ok := s.(Inspectable); ok {
		return presentKeys(s)
	}
	rv := reflect.ValueOf(s)
	if !rv.IsValid() || rv.Kind() != reflect.Pointer || rv.IsNil() {
		return presentKeys(s)
	}
	keys, decl := s.XKeys()
	decl.init()
	sv := rv.Elem()
	n := len(decl.names)
	ks := make([]string, 0, n+2)
	pt := presenceTable(decl, sv.Type())
	base := rv.UnsafePointer()
	var rest *Object
	if pt != nil {
		for i := range n {
			if pt.present(base, sv, decl, i) {
				ks = append(ks, decl.names[i])
			}
		}
		rest = pt.rest(base)
	} else {
		for i := range n {
			if fieldPresent(sv, decl, i) {
				ks = append(ks, decl.names[i])
			}
		}
		rest, _ = sv.Field(n).Interface().(*Object)
	}
	runtime.KeepAlive(s)
	if rest != nil {
		for _, k := range rest.keys {
			if rest.Get(k) != Undefined {
				ks = append(ks, k)
			}
		}
	}
	if *keys == nil || len(ks) < 2 {
		return ks
	}
	return orderNames(*keys, ks)
}

// orderNames is OrderKeys over names only.
func orderNames(keys *Keys, ks []string) []string {
	if len(ks) > 16 {
		return orderNamesMap(keys, ks)
	}
	out := make([]string, 0, len(ks))
	var used [16]bool
	for _, n := range keys.names {
		for i, k := range ks {
			if !used[i] && k == n {
				used[i] = true
				out = append(out, k)
				break
			}
		}
	}
	for i, k := range ks {
		if !used[i] {
			out = append(out, k)
		}
	}
	return out
}

func orderNamesMap(keys *Keys, ks []string) []string {
	vs := make([]Value, len(ks))
	out, _ := OrderKeys(keys, ks, vs)
	return out
}

// keyTouchInOrder reports whether s, whose properties are in field order,
// stays in field order with name added: name is present already, or no
// property after name's position (declared fields, then undeclared ones) is
// present. It reads presence only, without collecting values.
func keyTouchInOrder(s Ordered, decl *FieldOrder, name string) bool {
	if _, ok := s.(Inspectable); ok {
		return false
	}
	rv := reflect.ValueOf(s)
	if !rv.IsValid() || rv.Kind() != reflect.Pointer || rv.IsNil() {
		return false
	}
	decl.init()
	n := len(decl.names)
	idx, declared := decl.index[name]
	if !declared {
		// An undeclared property goes into the rest object, after every
		// declared field, in the rest object's own order.
		return true
	}
	sv := rv.Elem()
	pt := presenceTable(decl, sv.Type())
	if pt != nil {
		base := rv.UnsafePointer()
		if pt.present(base, sv, decl, idx) {
			runtime.KeepAlive(s)
			return true
		}
		for i := idx + 1; i < n; i++ {
			if pt.present(base, sv, decl, i) {
				runtime.KeepAlive(s)
				return false
			}
		}
		rest := pt.rest(base)
		runtime.KeepAlive(s)
		return rest == nil || len(rest.keys) == 0
	}
	if fieldPresent(sv, decl, idx) {
		return true
	}
	for i := idx + 1; i < n; i++ {
		if fieldPresent(sv, decl, i) {
			return false
		}
	}
	rest, _ := sv.Field(n).Interface().(*Object)
	return rest == nil || len(rest.keys) == 0
}

// fieldPresent reports whether declared field i of struct sv is an own
// property, as structInspect decides it.
func fieldPresent(sv reflect.Value, decl *FieldOrder, i int) bool {
	name := decl.names[i]
	if strings.HasPrefix(name, "\xfe") {
		return false
	}
	if !decl.optional(i) {
		return true
	}
	fv := fieldVal(sv, i)
	if fv.Kind() == reflect.Struct && fv.Type().PkgPath() == "scriptgo/rt" && strings.HasPrefix(fv.Type().Name(), "Opt[") {
		return fv.Field(1).Bool()
	}
	switch fv.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Func, reflect.Chan, reflect.UnsafePointer:
		return !fv.IsNil()
	case reflect.Interface:
		if fv.Type() == valueType {
			if decl.Opts[i] == '2' {
				return !fv.IsNil()
			}
			return !IsUndefined(fv.Interface())
		}
		return !fv.IsNil()
	}
	return true
}

// optional reports whether declared field i is optional.
func (f *FieldOrder) optional(i int) bool {
	return i < len(f.Opts) && (f.Opts[i] == '1' || f.Opts[i] == '2')
}

// KeyDelete is called when property name is deleted: added again, it goes
// last.
//
//go:noinline
func KeyDelete(s Ordered, name string) {
	keys, _ := s.XKeys()
	k := *keys
	if k == nil || !k.has(name) {
		return
	}
	if k.fresh {
		// Mutate in place while under construction so fresh stays true and
		// the pooled Keys stays owned by s until KeyDone.
		out := k.names[:0]
		for _, n := range k.names {
			if n != name {
				out = append(out, n)
			}
		}
		clear(k.names[len(out):])
		k.names = out
		return
	}
	names := make([]string, 0, len(k.names))
	for _, n := range k.names {
		if n != name {
			names = append(names, n)
		}
	}
	*keys = &Keys{names: names}
}

// keysOf lists the own properties of an object value in order.
func keysOf(src Value) []string {
	switch x := src.(type) {
	case *Object:
		return x.keys
	case interface{ inspectRecord() ([]string, []Value) }:
		ks, _ := x.inspectRecord()
		return ks
	case Inspectable:
		return presentKeys(x)
	case Ordered:
		return presentKeys(x)
	}
	return nil
}

// KeysFrom gives s, converted from the object src, src's property order.
//
//go:noinline
func KeysFrom[T Ordered](s T, src Value) T {
	if o, ok := src.(Ordered); ok {
		if k, _ := o.XKeys(); *k == nil {
			// src is in its type's field order: s is in its own unless
			// the two orders differ.
			if _, sd := s.XKeys(); sameOrder(o, sd) {
				return s
			}
		}
	}
	keys, decl := s.XKeys()
	*keys = normalKeys(keysOf(src), decl)
	return s
}

var orderCompat sync.Map // [2]*FieldOrder -> bool

// sameOrder reports whether src's field order lists the fields both types
// declare in the order of decl, and its other fields after them.
func sameOrder(src Ordered, decl *FieldOrder) bool {
	_, sd := src.XKeys()
	if sd == decl {
		return true
	}
	key := [2]*FieldOrder{sd, decl}
	if v, ok := orderCompat.Load(key); ok {
		return v.(bool)
	}
	ok := normalKeys(sd.init().names, decl) == nil
	orderCompat.Store(key, ok)
	return ok
}

// KeysSpreadStart lists the properties s has before a spread into it.
//
//go:noinline
func KeysSpreadStart(s Ordered) []string { return presentKeys(s) }

// KeysSpread records the property order after spreading src into s, which
// had the properties before: src's new properties go after them.
//
//go:noinline
func KeysSpread(s Ordered, before []string, src Value) {
	names := append([]string(nil), before...)
	seen := make(map[string]bool, len(before))
	for _, n := range before {
		seen[n] = true
	}
	for _, n := range keysOf(src) {
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	keys, decl := s.XKeys()
	*keys = normalKeys(names, decl)
}

// LitKeys is the key order of one object literal in the source, declared
// as static data (Names separated by NUL).
type LitKeys struct {
	Names string
	once  sync.Once
	keys  *Keys
}

// WithLit gives s, built by an object literal, the literal's key order.
//
//go:noinline
func WithLit[T Ordered](s T, lit *LitKeys) T {
	keys, decl := s.XKeys()
	lit.once.Do(func() { lit.keys = normalKeys(strings.Split(lit.Names, "\x00"), decl) })
	*keys = lit.keys
	return s
}

// OrderKeys lists InspectFields' keys and values in the order keys gives;
// properties keys does not list keep their place after those it does.
//
//go:noinline
func OrderKeys(keys *Keys, ks []string, vs []Value) ([]string, []Value) {
	if keys == nil || len(ks) < 2 {
		return ks, vs
	}
	pos := make(map[string]int, len(ks))
	for i, k := range ks {
		pos[k] = i
	}
	outK := make([]string, 0, len(ks))
	outV := make([]Value, 0, len(vs))
	used := make([]bool, len(ks))
	for _, n := range keys.names {
		if i, ok := pos[n]; ok && !used[i] {
			used[i] = true
			outK = append(outK, ks[i])
			outV = append(outV, vs[i])
		}
	}
	for i := range ks {
		if !used[i] {
			outK = append(outK, ks[i])
			outV = append(outV, vs[i])
		}
	}
	return outK, outV
}

// FinishFields completes InspectFields: the undeclared properties after the
// declared ones, then the object's own order.
//
//go:noinline
func FinishFields(rest *Object, keys *Keys, ks []string, vs []Value) (string, []string, []Value) {
	ks, vs = AppendRest(rest, ks, vs)
	ks, vs = OrderKeys(keys, ks, vs)
	return "", ks, vs
}

// KeyList collects the key order of an object literal with spreads while
// it is built: its fields are set one by one, so the order cannot be read
// back from them (a required field reads as present before it is set).
type KeyList struct {
	names []string
	seen  map[string]bool
}

// Add records a property the literal sets.
func (l *KeyList) Add(name string) {
	if l.seen == nil {
		l.seen = map[string]bool{}
	}
	if !l.seen[name] {
		l.seen[name] = true
		l.names = append(l.names, name)
	}
}

// AddFrom records the properties a spread of src sets.
//
//go:noinline
func (l *KeyList) AddFrom(src Value) {
	for _, n := range keysOf(src) {
		l.Add(n)
	}
}

// Apply gives s the collected order.
//
//go:noinline
func (l *KeyList) Apply(s Ordered) {
	keys, decl := s.XKeys()
	*keys = normalKeys(l.names, decl)
}

// InspectOf lists the own properties of any object value (InspectFields of
// a wrapper around one).
func InspectOf(v Value) (string, []string, []Value) {
	if x, ok := v.(Inspectable); ok {
		return x.InspectFields()
	}
	if x, ok := v.(Ordered); ok {
		return structInspect(x)
	}
	ks := ObjectKeysAny(v)
	vs := make([]Value, len(ks))
	for i, k := range ks {
		vs[i] = GetProp(v, k)
	}
	return "", ks, vs
}

var freshKeyPool = sync.Pool{
	New: func() any { return &Keys{names: make([]string, 0, 8)} },
}

// KeyFresh marks s, just allocated by new for a constructor function, as
// having no properties yet: KeyTouch lists them in the order the
// constructor assigns them, until KeyDone.
func KeyFresh(s Ordered) {
	keys, _ := s.XKeys()
	k := freshKeyPool.Get().(*Keys)
	k.names = k.names[:0]
	k.fresh = true
	*keys = k
}

// KeyDone ends the construction KeyFresh began.
func KeyDone(s Ordered) {
	keys, decl := s.XKeys()
	if k := *keys; k != nil && k.fresh {
		*keys = normalKeys(k.names, decl)
		clear(k.names)
		k.names = k.names[:0]
		k.fresh = false
		freshKeyPool.Put(k)
	}
}
