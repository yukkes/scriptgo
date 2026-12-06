package rt

import (
	"reflect"
	"strings"
	"unsafe"
)

// Presence of a generated struct's declared fields, read from memory by a
// table built once per struct type: KeyTouch asks it on every assignment of
// an optional field, which reflect made the hottest path of object setup.

const (
	presAlways  uint8 = iota // a required field: always an own property
	presNever                // a hidden field ("\xfe" name)
	presOptOk                // rt.Opt[T]: its Ok flag
	presWord                 // pointer, map, func, chan: non-nil
	presSlice                // slice: non-nil data
	presValue                // rt.Value: not nil nor undefined
	presValueSet             // rt.Value whose undefined is present: not nil
	presIface                // other interface: non-nil
	presReflect              // anything else: ask reflect
)

type presField struct {
	kind uint8
	off  uintptr
}

type presTable struct {
	typ     reflect.Type
	fields  []presField
	hasRest bool
	restOff uintptr
}

var objectPtrType = reflect.TypeFor[*Object]()

func presenceTable(decl *FieldOrder, st reflect.Type) *presTable {
	if pt := decl.pres.Load(); pt != nil {
		if pt.typ == st {
			return pt
		}
		return nil
	}
	decl.init()
	pt := &presTable{typ: st, fields: make([]presField, len(decl.names))}
	for i, name := range decl.names {
		f := st.Field(i)
		pf := presField{kind: presAlways, off: f.Offset}
		switch {
		case strings.HasPrefix(name, "\xfe"):
			pf.kind = presNever
		case !decl.optional(i):
		case f.Type == valueType && decl.Opts[i] == '2':
			pf.kind = presValueSet
		case f.Type.Kind() == reflect.Struct && f.Type.PkgPath() == "scriptgo/rt" && strings.HasPrefix(f.Type.Name(), "Opt[") && f.Type.NumField() >= 2 && f.Type.Field(1).Type.Kind() == reflect.Bool:
			pf.kind = presOptOk
			pf.off += f.Type.Field(1).Offset
		case f.Type.Kind() == reflect.Pointer || f.Type.Kind() == reflect.Map || f.Type.Kind() == reflect.Func || f.Type.Kind() == reflect.Chan || f.Type.Kind() == reflect.UnsafePointer:
			pf.kind = presWord
		case f.Type.Kind() == reflect.Slice:
			pf.kind = presSlice
		case f.Type == valueType:
			pf.kind = presValue
		case f.Type.Kind() == reflect.Interface:
			pf.kind = presIface
		case f.Type.Kind() == reflect.Struct:
			pf.kind = presReflect
		}
		pt.fields[i] = pf
	}
	if n := len(decl.names); n < st.NumField() {
		rf := st.Field(n)
		if rf.Type == objectPtrType {
			pt.hasRest = true
			pt.restOff = rf.Offset
		}
	}
	decl.pres.Store(pt)
	return pt
}

func (pt *presTable) rest(base unsafe.Pointer) *Object {
	if !pt.hasRest {
		return nil
	}
	return *(**Object)(unsafe.Add(base, pt.restOff))
}

// present reports whether declared field i of the struct at base is an own
// property.
func (pt *presTable) present(base unsafe.Pointer, sv reflect.Value, decl *FieldOrder, i int) bool {
	pf := pt.fields[i]
	p := unsafe.Add(base, pf.off)
	switch pf.kind {
	case presAlways:
		return true
	case presNever:
		return false
	case presOptOk:
		return *(*bool)(p)
	case presWord, presSlice, presIface:
		// First word is the pointer, slice data pointer, or interface tab/type:
		// zero iff nil. Reading as uintptr avoids interpreting an iface tab as
		// an eface type or scanning a non-heap pointer.
		return *(*uintptr)(p) != 0
	case presValue:
		v := *(*Value)(p)
		return v != nil && !IsUndefined(v)
	case presValueSet:
		return *(*Value)(p) != nil
	}
	return fieldPresent(sv, decl, i)
}
