package rt

import (
	"reflect"
	"sync"
	"unsafe"
)

// Field reads and writes by name on a generated struct (structGetField,
// structSetField) for the common field types, through each field's offset
// rather than reflect.Value: a dynamic property access on a struct (a value
// typed as a union of a class and an object literal, say) is frequent.

type fastKind uint8

const (
	fastNone fastKind = iota
	fastF64
	fastBool
	fastStr
	fastValue
	fastPtr
	fastOptF64
	fastOptBool
	fastOptStr
	fastRest // the undeclared properties' *Object, after the declared fields
)

type fastField struct {
	off  uintptr
	kind fastKind
	typ  unsafe.Pointer // the field type's type word (fastPtr)
}

type eface struct {
	typ, data unsafe.Pointer
}

type fastTable struct {
	typ    unsafe.Pointer // eface type word of *T
	fields []fastField
}

var (
	stringType     = reflect.TypeFor[string]()
	optF64Type     = reflect.TypeFor[Opt[float64]]()
	optBoolType    = reflect.TypeFor[Opt[bool]]()
	optStringType  = reflect.TypeFor[Opt[string]]()
	fastFieldsByTy sync.Map // fallback for shared FieldOrder: struct pointer type word -> []fastField
)

// fastFieldsOf is the declared fields' layout of the struct s points to, by
// the struct pointer's type word t (decl's fields come first, in order).
func fastFieldsOf(s Ordered, decl *FieldOrder, t unsafe.Pointer, n int) []fastField {
	if ft := decl.fast.Load(); ft != nil && ft.typ == t {
		return ft.fields
	}
	return fastFieldsOfSlow(s, decl, t, n)
}

//go:noinline
func fastFieldsOfSlow(s Ordered, decl *FieldOrder, t unsafe.Pointer, n int) []fastField {
	if ff, ok := fastFieldsByTy.Load(t); ok {
		return ff.([]fastField)
	}
	st := reflect.TypeOf(s).Elem()
	fieldBase, restIdx := structLayout(st, n)
	ff := make([]fastField, n+1)
	if restIdx >= 0 {
		ff[n] = fastField{off: st.Field(restIdx).Offset, kind: fastRest}
	}
	for i := 0; i < n && fieldBase+i < st.NumField(); i++ {
		f := st.Field(decl.goFieldIdx(fieldBase, i))
		ff[i].off = f.Offset
		switch f.Type {
		case float64Type:
			ff[i].kind = fastF64
		case boolType:
			ff[i].kind = fastBool
		case stringType:
			ff[i].kind = fastStr
		case valueType:
			ff[i].kind = fastValue
		case optF64Type:
			ff[i].kind = fastOptF64
		case optBoolType:
			ff[i].kind = fastOptBool
		case optStringType:
			ff[i].kind = fastOptStr
		default:
			if f.Type.Kind() == reflect.Pointer || f.Type.Kind() == reflect.Func {
				ff[i].kind = fastPtr
				z := reflect.Zero(f.Type).Interface()
				ff[i].typ = (*eface)(unsafe.Pointer(&z)).typ
			}
		}
	}
	decl.fast.CompareAndSwap(nil, &fastTable{typ: t, fields: ff})
	fastFieldsByTy.Store(t, ff)
	return ff
}

// fastGet reads declared field i of s, if its type is a common one.
func fastGet(s Ordered, decl *FieldOrder, e *eface, i int) (Value, bool) {
	if e.data == nil {
		return nil, false
	}
	f := fastFieldsOf(s, decl, e.typ, len(decl.names))[i]
	p := unsafe.Add(e.data, f.off)
	switch f.kind {
	case fastF64:
		return BoxNum(*(*float64)(p)), true
	case fastBool:
		return *(*bool)(p), true
	case fastStr:
		return *(*string)(p), true
	case fastValue:
		return *(*Value)(p), true
	case fastPtr:
		var v any
		ve := (*eface)(unsafe.Pointer(&v))
		ve.typ, ve.data = f.typ, *(*unsafe.Pointer)(p)
		return v, true
	case fastOptF64:
		if o := (*Opt[float64])(p); o.Ok {
			return BoxNum(o.V), true
		}
		return Undefined, true
	case fastOptBool:
		if o := (*Opt[bool])(p); o.Ok {
			return o.V, true
		}
		return Undefined, true
	case fastOptStr:
		if o := (*Opt[string])(p); o.Ok {
			return o.V, true
		}
		return Undefined, true
	}
	return nil, false
}

// fastSet writes v to declared field i of s, if the field's type is a common
// one and v needs no conversion beyond what setFieldFromDyn does in place.
func fastSet(s Ordered, decl *FieldOrder, e *eface, i int, v Value) bool {
	if e.data == nil {
		return false
	}
	f := fastFieldsOf(s, decl, e.typ, len(decl.names))[i]
	p := unsafe.Add(e.data, f.off)
	switch f.kind {
	case fastF64:
		*(*float64)(p) = ToNumber(v)
	case fastBool:
		*(*bool)(p) = Truthy(v)
	case fastStr:
		*(*string)(p) = ToString(v)
	case fastValue:
		*(*Value)(p) = v
	case fastPtr:
		if IsNullish(v) {
			*(*unsafe.Pointer)(p) = nil
			return true
		}
		ve := (*eface)(unsafe.Pointer(&v))
		if ve.typ != f.typ {
			return false
		}
		*(*unsafe.Pointer)(p) = ve.data
	case fastOptF64, fastOptBool, fastOptStr:
		if IsNullish(v) {
			switch f.kind {
			case fastOptF64:
				*(*Opt[float64])(p) = Opt[float64]{}
			case fastOptBool:
				*(*Opt[bool])(p) = Opt[bool]{}
			default:
				*(*Opt[string])(p) = Opt[string]{}
			}
			return true
		}
		switch x := v.(type) {
		case float64:
			if f.kind != fastOptF64 {
				return false
			}
			*(*Opt[float64])(p) = Opt[float64]{V: x, Ok: true}
		case bool:
			if f.kind != fastOptBool {
				return false
			}
			*(*Opt[bool])(p) = Opt[bool]{V: x, Ok: true}
		case string:
			if f.kind != fastOptStr {
				return false
			}
			*(*Opt[string])(p) = Opt[string]{V: x, Ok: true}
		default:
			return false
		}
	default:
		return false
	}
	return true
}

// fastRestOf is the undeclared properties' bag of s (nil if none), and
// whether s's layout has one where expected.
func fastRestOf(s Ordered, decl *FieldOrder, e *eface) (*Object, bool) {
	f := fastFieldsOf(s, decl, e.typ, len(decl.names))[len(decl.names)]
	if f.kind != fastRest {
		return nil, false
	}
	return *(**Object)(unsafe.Add(e.data, f.off)), true
}

// fastRestPtr returns a pointer to s's X_rest field if present.
func fastRestPtr(s Ordered, decl *FieldOrder, e *eface) (**Object, bool) {
	f := fastFieldsOf(s, decl, e.typ, len(decl.names))[len(decl.names)]
	if f.kind != fastRest {
		return nil, false
	}
	return (**Object)(unsafe.Add(e.data, f.off)), true
}
