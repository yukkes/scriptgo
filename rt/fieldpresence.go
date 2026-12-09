package rt

import (
	"math"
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
	presWord                 // pointer, map, func, chan, slice, non-Value iface, or presValueSet: first word != 0
	presValue                // rt.Value: not nil nor undefined
	presReflect              // anything else: ask reflect
)

type presField struct {
	off  uint32
	kind uint8
}

type presTable struct {
	typ          reflect.Type
	ifaceTab     uintptr // Ordered itab for *T when T is not Inspectable (0 if unset)
	fields       []presField
	hasRest      bool
	fastZeroTail bool // declared fields are contiguous at the tail with no presReflect
	restOff      uintptr
	size         uintptr
}

type ifaceHeader struct {
	tab  uintptr
	data unsafe.Pointer
}

var objectPtrType = reflect.TypeFor[*Object]()

// fastPres returns the cached presTable and struct pointer for s without
// reflect.ValueOf when s matches the cached Ordered itab.
func (f *FieldOrder) fastPres(s Ordered) (*presTable, unsafe.Pointer) {
	pt := f.pres.Load()
	if pt == nil || pt.ifaceTab == 0 {
		return nil, nil
	}
	h := *(*ifaceHeader)(unsafe.Pointer(&s))
	if h.tab != pt.ifaceTab || h.data == nil {
		return nil, nil
	}
	return pt, h.data
}

func presenceTable(decl *FieldOrder, st reflect.Type, tab uintptr) *presTable {
	if pt := decl.pres.Load(); pt != nil {
		if pt.typ == st {
			return pt
		}
		return nil
	}
	decl.init()
	fieldBase, restIdx := structLayout(st, len(decl.names))
	pt := &presTable{
		typ:          st,
		ifaceTab:     tab,
		fields:       make([]presField, len(decl.names)),
		fastZeroTail: fieldBase == 2 && st.Size() <= math.MaxUint32,
		size:         st.Size(),
	}
	var prevOff uint32
	for i, name := range decl.names {
		f := st.Field(fieldBase + i)
		if f.Offset > math.MaxUint32 {
			return nil
		}
		pf := presField{kind: presAlways, off: uint32(f.Offset)}
		switch {
		case strings.HasPrefix(name, "\xfe"):
			pf.kind = presNever
		case !decl.optional(i):
		case f.Type == valueType && decl.Opts[i] == '2':
			pf.kind = presWord
		case f.Type.Kind() == reflect.Struct && f.Type.PkgPath() == "scriptgo/rt" && strings.HasPrefix(f.Type.Name(), "Opt[") && f.Type.NumField() >= 2 && f.Type.Field(1).Type.Kind() == reflect.Bool:
			pf.kind = presOptOk
			okOff := f.Offset + f.Type.Field(1).Offset
			if okOff > math.MaxUint32 {
				return nil
			}
			pf.off = uint32(okOff)
		case f.Type.Kind() == reflect.Pointer || f.Type.Kind() == reflect.Map || f.Type.Kind() == reflect.Func || f.Type.Kind() == reflect.Chan || f.Type.Kind() == reflect.UnsafePointer || f.Type.Kind() == reflect.Slice:
			pf.kind = presWord
		case f.Type == valueType:
			pf.kind = presValue
		case f.Type.Kind() == reflect.Interface:
			pf.kind = presWord
		case f.Type.Kind() == reflect.Struct:
			pf.kind = presReflect
			pt.fastZeroTail = false
		}
		if i > 0 && pf.off < prevOff {
			pt.fastZeroTail = false
		}
		prevOff = pf.off
		pt.fields[i] = pf
	}
	if restIdx >= 0 {
		pt.hasRest = true
		pt.restOff = st.Field(restIdx).Offset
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
func (pt *presTable) present(base unsafe.Pointer, s Ordered, decl *FieldOrder, i int) bool {
	pf := pt.fields[i]
	p := unsafe.Add(base, uintptr(pf.off))
	switch pf.kind {
	case presWord:
		// First word is the pointer, slice data pointer, or interface tab/type:
		// zero iff nil. Reading as uintptr avoids interpreting an iface tab as
		// an eface type or scanning a non-heap pointer.
		return *(*uintptr)(p) != 0
	case presOptOk:
		return *(*bool)(p)
	case presAlways:
		return true
	case presNever:
		return false
	case presValue:
		if *(*uintptr)(p) == 0 {
			return false
		}
		v := *(*Value)(p)
		return v != Undefined && !isUndefined(v)
	}
	return fieldPresent(reflect.ValueOf(s).Elem(), decl, i)
}

// firstPresentAfter returns the lowest index >= start that is present, or -1.
func (pt *presTable) firstPresentAfter(base unsafe.Pointer, s Ordered, decl *FieldOrder, start int) int {
	fields := pt.fields
	if start >= len(fields) {
		return -1
	}
	if pt.fastZeroTail && start > decl.lastReqIdx && len(fields)-start >= 8 {
		// All declared fields from start onward are optional/hidden and live
		// contiguously in [startOff, pt.size): an all-zero memory tail proves
		// none of them is present without switching per field.
		p := uintptr(fields[start].off)
		end := pt.size
		for p < end && p&7 != 0 {
			if *(*byte)(unsafe.Add(base, p)) != 0 {
				goto scanFields
			}
			p++
		}
		for p+32 <= end {
			if (*(*uint64)(unsafe.Add(base, p)) |
				*(*uint64)(unsafe.Add(base, p+8)) |
				*(*uint64)(unsafe.Add(base, p+16)) |
				*(*uint64)(unsafe.Add(base, p+24))) != 0 {
				goto scanFields
			}
			p += 32
		}
		for p+8 <= end {
			if *(*uint64)(unsafe.Add(base, p)) != 0 {
				goto scanFields
			}
			p += 8
		}
		for p < end {
			if *(*byte)(unsafe.Add(base, p)) != 0 {
				goto scanFields
			}
			p++
		}
		return -1
	scanFields:
		for start < len(fields) && uintptr(fields[start].off)+8 <= p {
			start++
		}
	}
	for i := start; i < len(fields); i++ {
		pf := fields[i]
		switch pf.kind {
		case presWord:
			if *(*uintptr)(unsafe.Add(base, uintptr(pf.off))) != 0 {
				return i
			}
		case presOptOk:
			if *(*bool)(unsafe.Add(base, uintptr(pf.off))) {
				return i
			}
		case presAlways:
			return i
		case presNever:
		case presValue:
			p := unsafe.Add(base, uintptr(pf.off))
			if *(*uintptr)(p) != 0 {
				v := *(*Value)(p)
				if v != Undefined && !isUndefined(v) {
					return i
				}
			}
		default:
			if fieldPresent(reflect.ValueOf(s).Elem(), decl, i) {
				return i
			}
		}
	}
	return -1
}

// appendPresent appends the names of all present declared fields in [lo, hi) to dst.
func (pt *presTable) appendPresent(dst []string, base unsafe.Pointer, s Ordered, decl *FieldOrder, lo, hi int) []string {
	fields := pt.fields
	names := decl.names
	for i := lo; i < hi; i++ {
		pf := fields[i]
		switch pf.kind {
		case presWord:
			if *(*uintptr)(unsafe.Add(base, uintptr(pf.off))) != 0 {
				dst = append(dst, names[i])
			}
		case presOptOk:
			if *(*bool)(unsafe.Add(base, uintptr(pf.off))) {
				dst = append(dst, names[i])
			}
		case presAlways:
			dst = append(dst, names[i])
		case presNever:
		case presValue:
			p := unsafe.Add(base, uintptr(pf.off))
			if *(*uintptr)(p) != 0 {
				v := *(*Value)(p)
				if v != Undefined && !isUndefined(v) {
					dst = append(dst, names[i])
				}
			}
		default:
			if fieldPresent(reflect.ValueOf(s).Elem(), decl, i) {
				dst = append(dst, names[i])
			}
		}
	}
	return dst
}

// appendPresentIdxs appends the indices of all present declared fields in [lo, hi) to dst.
func (pt *presTable) appendPresentIdxs(dst []int16, base unsafe.Pointer, s Ordered, decl *FieldOrder, lo, hi int) []int16 {
	fields := pt.fields
	for i := lo; i < hi; i++ {
		pf := fields[i]
		switch pf.kind {
		case presWord:
			if *(*uintptr)(unsafe.Add(base, uintptr(pf.off))) != 0 {
				dst = append(dst, int16(i))
			}
		case presOptOk:
			if *(*bool)(unsafe.Add(base, uintptr(pf.off))) {
				dst = append(dst, int16(i))
			}
		case presAlways:
			dst = append(dst, int16(i))
		case presNever:
		case presValue:
			p := unsafe.Add(base, uintptr(pf.off))
			if *(*uintptr)(p) != 0 {
				v := *(*Value)(p)
				if v != Undefined && !isUndefined(v) {
					dst = append(dst, int16(i))
				}
			}
		default:
			if fieldPresent(reflect.ValueOf(s).Elem(), decl, i) {
				dst = append(dst, int16(i))
			}
		}
	}
	return dst
}
