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
	skip64       []uint16 // when >0 for optional tail field i: next field idx past [off, off+64)
	hasRest      bool
	hasHi        bool
	fastZeroTail bool // declared fields are contiguous at the tail with no presReflect
	restOff      uintptr
	hiOff        uintptr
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
		fastZeroTail: len(decl.GoIdx) == 0 && fieldBase == 2 && st.Size() <= math.MaxUint32,
		size:         st.Size(),
	}
	var prevOff uint32
	for i, name := range decl.names {
		f := st.Field(decl.goFieldIdx(fieldBase, i))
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
		if pf.kind == presAlways && i > decl.lastReqIdx {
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
	if hiIdx := fieldBase + len(decl.names); hiIdx < st.NumField() && st.Field(hiIdx).Name == "X_hi" {
		pt.hasHi = true
		pt.hiOff = st.Field(hiIdx).Offset
	}
	if pt.fastZeroTail && len(decl.names) >= 16 && len(decl.names) <= math.MaxUint16 {
		skip64 := make([]uint16, len(decl.names))
		anySkip := false
		for i := decl.lastReqIdx + 1; i < len(decl.names); i++ {
			p := uintptr(pt.fields[i].off)
			if p&7 != 0 || p+64 > pt.size {
				continue
			}
			j := i
			for j < len(decl.names) {
				pf := pt.fields[j]
				if pf.kind == presNever {
					j++
					continue
				}
				if pf.kind == presOptOk {
					if uintptr(pf.off) >= p+64 {
						break
					}
				} else if uintptr(pf.off)+8 > p+64 {
					break
				}
				j++
			}
			if j-i >= 4 {
				skip64[i] = uint16(j)
				anySkip = true
			}
		}
		if anySkip {
			pt.skip64 = skip64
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

func (pt *presTable) hiPtr(base unsafe.Pointer) *uint16 {
	if !pt.hasHi {
		return nil
	}
	return (*uint16)(unsafe.Add(base, pt.hiOff))
}

func (pt *presTable) scanLimit(base unsafe.Pointer, decl *FieldOrder) int {
	n := len(pt.fields)
	if !pt.hasHi {
		return n
	}
	hi := int(*(*uint16)(unsafe.Add(base, pt.hiOff)))
	if decl.lastReqIdx > hi {
		hi = decl.lastReqIdx
	}
	if hi+1 < n {
		return hi + 1
	}
	return n
}

func (pt *presTable) bumpHi(base unsafe.Pointer, idx int) {
	if !pt.hasHi || idx < 0 {
		return
	}
	p := (*uint16)(unsafe.Add(base, pt.hiOff))
	if idx > math.MaxUint16 {
		*p = math.MaxUint16
	} else if uint16(idx) > *p {
		*p = uint16(idx)
	}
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
	return pt.firstPresentAfterLimit(base, s, decl, start, len(pt.fields))
}

// firstPresentAfterLimit returns the lowest index in [start, limit) that is present, or -1.
func (pt *presTable) firstPresentAfterLimit(base unsafe.Pointer, s Ordered, decl *FieldOrder, start, limit int) int {
	fields := pt.fields
	if limit > len(fields) {
		limit = len(fields)
	}
	if start >= limit {
		return -1
	}
	if pt.fastZeroTail && limit == len(fields) && start > decl.lastReqIdx && len(fields)-start >= 8 {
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
		for start < limit && uintptr(fields[start].off)+8 <= p {
			start++
		}
	}
	for i := start; i < limit; i++ {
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
	skip64 := pt.skip64
	noSkipUntil := 0
	for i := lo; i < hi; i++ {
		if skip64 != nil && i >= noSkipUntil {
			if next := int(skip64[i]); next > 0 && next <= hi {
				p := uintptr(fields[i].off)
				if (*(*uint64)(unsafe.Add(base, p)) |
					*(*uint64)(unsafe.Add(base, p+8)) |
					*(*uint64)(unsafe.Add(base, p+16)) |
					*(*uint64)(unsafe.Add(base, p+24)) |
					*(*uint64)(unsafe.Add(base, p+32)) |
					*(*uint64)(unsafe.Add(base, p+40)) |
					*(*uint64)(unsafe.Add(base, p+48)) |
					*(*uint64)(unsafe.Add(base, p+56))) == 0 {
					i = next - 1
					continue
				}
				noSkipUntil = next
			}
		}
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
	skip64 := pt.skip64
	noSkipUntil := 0
	for i := lo; i < hi; i++ {
		if skip64 != nil && i >= noSkipUntil {
			if next := int(skip64[i]); next > 0 && next <= hi {
				p := uintptr(fields[i].off)
				if (*(*uint64)(unsafe.Add(base, p)) |
					*(*uint64)(unsafe.Add(base, p+8)) |
					*(*uint64)(unsafe.Add(base, p+16)) |
					*(*uint64)(unsafe.Add(base, p+24)) |
					*(*uint64)(unsafe.Add(base, p+32)) |
					*(*uint64)(unsafe.Add(base, p+40)) |
					*(*uint64)(unsafe.Add(base, p+48)) |
					*(*uint64)(unsafe.Add(base, p+56))) == 0 {
					i = next - 1
					continue
				}
				noSkipUntil = next
			}
		}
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
