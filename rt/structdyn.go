package rt

import (
	"reflect"
	"strings"
	"sync"
	"unsafe"
)

// structLayout returns the reflect field index of declared field 0 and the
// reflect field index of X_rest (-1 if absent) for struct type st.
// Generated structs place X_keys and X_rest at fields 0 and 1 so they share
// cache line 0 with the hottest declared fields; hand-written test structs may
// place them after the declared fields.
func structLayout(st reflect.Type, numDecl int) (fieldBase int, restIdx int) {
	if st.NumField() >= 2 && st.Field(0).Name == "X_keys" && st.Field(1).Name == "X_rest" {
		return 2, 1
	}
	if numDecl < st.NumField() && st.Field(numDecl).Type == objectPtrType {
		return 0, numDecl
	}
	return 0, -1
}

func fieldVal(sv reflect.Value, i int) reflect.Value {
	fv := sv.Field(i)
	if !fv.CanInterface() {
		fv = reflect.NewAt(fv.Type(), unsafe.Pointer(fv.UnsafeAddr())).Elem()
	}
	return fv
}

// Shared runtime field inspection, dynamic access, and dyn->struct conversion
// for generated data structs (rt.Ordered). Using FieldOrder metadata plus
// reflect field access (without reflect.MethodByName, keeping Go linker method
// DCE intact) replaces thousands of generated InspectFields / GetField /
// SetField / as_Struct methods.

var voidType = reflect.TypeFor[Void]()

// CloneStruct returns a shallow copy of src (with cloned X_rest) or a fresh
// zero struct of type T when src is nil. When kl is non-nil, src's keys are
// recorded into kl for subsequent property overrides.
func CloneStruct[T any, PT interface {
	*T
	Ordered
}](src PT, kl *KeyList) PT {
	out := new(T)
	if src == nil {
		return out
	}
	*out = *src
	srcKeys, decl := src.XKeys()
	if k := *srcKeys; k != nil && k.fresh {
		// Never share a mutable fresh Keys: copy its snapshot as immutable.
		k.syncFreshNames(decl)
		outKeys, _ := PT(out).XKeys()
		*outKeys = &Keys{names: append([]string(nil), k.names...)}
	}
	decl.init()
	n := len(decl.names)
	sv := reflect.ValueOf(out).Elem()
	if _, restIdx := structLayout(sv.Type(), n); restIdx >= 0 {
		restField := sv.Field(restIdx)
		if rest, _ := restField.Interface().(*Object); rest != nil {
			restField.Set(reflect.ValueOf(MergeRest(nil, rest)))
		}
	}
	if kl != nil {
		kl.AddFrom(src)
	}
	return out
}

//go:noinline
func structInspect(s Ordered) (string, []string, []Value) {
	rv := reflect.ValueOf(s)
	if !rv.IsValid() || rv.IsNil() {
		return "", nil, nil
	}
	keys, decl := s.XKeys()
	decl.init()
	sv := rv.Elem()
	n := len(decl.names)
	fieldBase, restIdx := structLayout(sv.Type(), n)
	var ks []string
	var vs []Value
	for i, name := range decl.names {
		if strings.HasPrefix(name, "\xfe") {
			continue
		}
		fv := fieldVal(sv, decl.goFieldIdx(fieldBase, i))
		opt := decl.optional(i)
		if opt {
			if fv.Kind() == reflect.Struct && fv.Type().PkgPath() == "scriptgo/rt" && strings.HasPrefix(fv.Type().Name(), "Opt[") {
				if fv.Field(1).Bool() {
					ks = append(ks, name)
					vs = append(vs, fv.Field(0).Interface())
				}
				continue
			}
			switch fv.Kind() {
			case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Func:
				if !fv.IsNil() {
					ks = append(ks, name)
					vs = append(vs, fv.Interface())
				}
				continue
			case reflect.Interface:
				if fv.Type() == valueType {
					v := fv.Interface()
					if decl.Opts[i] == '2' {
						if v != nil {
							ks = append(ks, name)
							vs = append(vs, v)
						}
					} else if !IsUndefined(v) {
						ks = append(ks, name)
						vs = append(vs, v)
					}
				} else if !fv.IsNil() {
					ks = append(ks, name)
					vs = append(vs, fv.Interface())
				}
				continue
			}
		}
		val := fv.Interface()
		if o, ok := val.(optValuer); ok {
			val = o.OptValue()
		}
		ks = append(ks, name)
		vs = append(vs, val)
	}
	var rest *Object
	if restIdx >= 0 {
		rest, _ = sv.Field(restIdx).Interface().(*Object)
	}
	if k := *keys; k != nil && k.fresh {
		k.syncFreshNames(decl)
	}
	return FinishFields(rest, *keys, ks, vs)
}

//go:noinline
func structGetField(s Ordered, name string) (Value, bool) {
	a := any(s)
	if a == nil {
		return nil, false
	}
	e := (*eface)(unsafe.Pointer(&a))
	if e.data == nil {
		return nil, false
	}
	if _, decl := s.XKeys(); decl != nil {
		if i, ok := decl.lookupIdx(name); ok {
			if v, ok := fastGet(s, decl, e, i); ok {
				return v, true
			}
		} else if rest, ok := fastRestOf(s, decl, e); ok {
			return RestGet(rest, name)
		}
	}
	rv := reflect.ValueOf(s)
	if !rv.IsValid() || rv.IsNil() {
		return nil, false
	}
	_, decl := s.XKeys()
	decl.init()
	sv := rv.Elem()
	fieldBase, restIdx := structLayout(sv.Type(), len(decl.names))
	if i, ok := decl.index[name]; ok {
		fv := fieldVal(sv, decl.goFieldIdx(fieldBase, i))
		switch fv.Kind() {
		case reflect.Float64:
			if fv.Type() == float64Type {
				return BoxNum(fv.Float()), true
			}
		case reflect.Bool:
			if fv.Type() == boolType {
				return fv.Bool(), true
			}
		case reflect.Interface:
			if fv.Type() == valueType {
				return *(*Value)(unsafe.Pointer(fv.UnsafeAddr())), true
			}
		case reflect.Pointer:
			return fv.Interface(), true
		case reflect.Struct:
			if ft := fv.Type(); ft.PkgPath() == "scriptgo/rt" && strings.HasPrefix(ft.Name(), "Opt[") {
				// Opt[T].OptValue without boxing the Opt.
				if !fv.Field(1).Bool() {
					return Undefined, true
				}
				inner := fv.Field(0)
				if inner.Type() == float64Type {
					return BoxNum(inner.Float()), true
				}
				if inner.Type() == boolType {
					return inner.Bool(), true
				}
				return inner.Interface(), true
			}
		}
		val := fv.Interface()
		if o, ok := val.(optValuer); ok {
			val = o.OptValue()
		}
		return val, true
	}
	if restIdx < 0 {
		return nil, false
	}
	rest, _ := sv.Field(restIdx).Interface().(*Object)
	return RestGet(rest, name)
}

//go:noinline
func structSetField(s Ordered, name string, v Value) bool {
	a := any(s)
	if a == nil {
		return false
	}
	e := (*eface)(unsafe.Pointer(&a))
	if e.data == nil {
		return false
	}
	keys, decl := s.XKeys()
	if i, ok := decl.lookupIdx(name); ok {
		if decl.optional(i) || (*keys != nil && (*keys).fresh) {
			KeyTouchAt(s, i)
		}
		if decl.optional(i) && decl.Opts[i] == '2' && v == nil {
			v = Undefined
		}
		if fastSet(s, decl, e, i, v) {
			return true
		}
		rv := reflect.ValueOf(s)
		if !rv.IsValid() || rv.IsNil() {
			return false
		}
		sv := rv.Elem()
		fieldBase, _ := structLayout(sv.Type(), len(decl.names))
		setFieldFromDyn(fieldVal(sv, decl.goFieldIdx(fieldBase, i)), v)
		return true
	}
	// Undeclared properties sit in X_rest after all declared fields, so when
	// *keys == nil no key-order update is needed.
	if k := *keys; k != nil {
		keyTouchWithKeys(keys, decl, s, k, name)
	}
	if rp, ok := fastRestPtr(s, decl, e); ok {
		*rp = RestPut(*rp, name, v)
		return true
	}
	rv := reflect.ValueOf(s)
	if !rv.IsValid() || rv.IsNil() {
		return false
	}
	sv := rv.Elem()
	_, restIdx := structLayout(sv.Type(), len(decl.names))
	if restIdx < 0 {
		return true
	}
	restField := sv.Field(restIdx)
	rest, _ := restField.Interface().(*Object)
	rest = RestPut(rest, name, v)
	restField.Set(reflect.ValueOf(rest))
	return true
}

//go:noinline
func structSetNumField(s Ordered, name string, n float64) bool {
	a := any(s)
	if a == nil {
		return false
	}
	e := (*eface)(unsafe.Pointer(&a))
	if e.data == nil {
		return false
	}
	keys, decl := s.XKeys()
	i, ok := decl.lookupIdx(name)
	if !ok {
		return false
	}
	f := fastFieldsOf(s, decl, e.typ, len(decl.names))[i]
	switch f.kind {
	case fastF64:
		if decl.optional(i) || (*keys != nil && (*keys).fresh) {
			KeyTouchAt(s, i)
		}
		*(*float64)(unsafe.Add(e.data, f.off)) = n
		return true
	case fastOptF64:
		if decl.optional(i) || (*keys != nil && (*keys).fresh) {
			KeyTouchAt(s, i)
		}
		*(*Opt[float64])(unsafe.Add(e.data, f.off)) = Opt[float64]{V: n, Ok: true}
		return true
	}
	return false
}

// setFieldFromDyn stores v in the addressable field fv as convertForField
// converts it, writing the common field kinds in place: no reflect.Value is
// boxed for a number, string, boolean, optional or same-typed pointer.
func setFieldFromDyn(fv reflect.Value, v Value) {
	ft := fv.Type()
	if ft == valueType {
		*(*Value)(unsafe.Pointer(fv.UnsafeAddr())) = v
		return
	}
	switch ft.Kind() {
	case reflect.Float64:
		fv.SetFloat(ToNumber(v))
		return
	case reflect.String:
		fv.SetString(ToString(v))
		return
	case reflect.Bool:
		fv.SetBool(Truthy(v))
		return
	case reflect.Pointer:
		if IsNullish(v) {
			fv.SetZero()
			return
		}
		if rv := reflect.ValueOf(v); rv.Type() == ft {
			fv.Set(rv)
			return
		}
	case reflect.Struct:
		if ft.PkgPath() == "scriptgo/rt" && strings.HasPrefix(ft.Name(), "Opt[") {
			if IsNullish(v) {
				fv.SetZero()
				return
			}
			inner := fv.Field(0)
			switch inner.Kind() {
			case reflect.Float64:
				if f, ok := v.(float64); ok {
					inner.SetFloat(f)
					fv.Field(1).SetBool(true)
					return
				}
			case reflect.String:
				if str, ok := v.(string); ok {
					inner.SetString(str)
					fv.Field(1).SetBool(true)
					return
				}
			case reflect.Bool:
				if b, ok := v.(bool); ok {
					inner.SetBool(b)
					fv.Field(1).SetBool(true)
					return
				}
			}
		}
	}
	fv.Set(convertForField(v, ft))
}

// convertForField converts a dynamic Value v to Go field type ft with the same
// semantics as the emitter's convertFieldExpr(v, Dyn, ft).
//
//go:noinline
func convertForField(v Value, ft reflect.Type) reflect.Value {
	if ft == valueType {
		if v == nil {
			return reflect.Zero(ft)
		}
		return reflect.ValueOf(v)
	}
	if ft == voidType {
		return reflect.Zero(ft)
	}
	switch ft.Kind() {
	case reflect.Float64:
		return reflect.ValueOf(ToNumber(v))
	case reflect.String:
		return reflect.ValueOf(ToString(v))
	case reflect.Bool:
		return reflect.ValueOf(Truthy(v))
	case reflect.Struct:
		if ft.PkgPath() == "scriptgo/rt" && strings.HasPrefix(ft.Name(), "Opt[") {
			if IsNullish(v) {
				return reflect.Zero(ft)
			}
			innerT := ft.Field(0).Type
			out := reflect.New(ft).Elem()
			if rv := reflect.ValueOf(v); rv.IsValid() && rv.Type().AssignableTo(innerT) {
				out.Field(0).Set(rv.Convert(innerT))
				out.Field(1).SetBool(true)
				return out
			}
			switch innerT.Kind() {
			case reflect.Float64:
				out.Field(0).SetFloat(ToNumber(v))
				out.Field(1).SetBool(true)
				return out
			case reflect.String:
				out.Field(0).SetString(ToString(v))
				out.Field(1).SetBool(true)
				return out
			case reflect.Bool:
				out.Field(0).SetBool(Truthy(v))
				out.Field(1).SetBool(true)
				return out
			}
			return reflect.Zero(ft)
		}
	}
	if f := fromDyn[ft]; f != nil {
		if r := f(v); r.IsValid() {
			return r
		}
		return reflect.Zero(ft)
	}
	if ft.Kind() == reflect.Pointer {
		if IsNullish(v) {
			return reflect.Zero(ft)
		}
		if rv := reflect.ValueOf(v); rv.IsValid() && rv.Type().AssignableTo(ft) {
			return rv.Convert(ft)
		}
		zeroIface := reflect.Zero(ft).Interface()
		if _, ok := zeroIface.(Ordered); ok {
			return structFromDynReflect(v, ft)
		}
		if _, ok := zeroIface.(goArray); ok {
			return asArrayForField(v, ft)
		}
		if _, ok := zeroIface.(recordCoreProvider); ok {
			return recordFromDynReflect(v, ft)
		}
		return asValueReflect(v, ft)
	}
	switch ft.Kind() {
	case reflect.Interface, reflect.Func, reflect.Slice, reflect.Map:
		return asValueReflect(v, ft)
	}
	if v != nil {
		if rv := reflect.ValueOf(v); rv.Type().AssignableTo(ft) {
			return rv.Convert(ft)
		}
	}
	return reflect.Zero(ft)
}

func asArrayForField(v Value, target reflect.Type) reflect.Value {
	if IsNullish(v) {
		return reflect.Zero(target)
	}
	if rv := reflect.ValueOf(v); rv.IsValid() && rv.Type().AssignableTo(target) {
		return rv.Convert(target)
	}
	out := reflect.New(target.Elem())
	sliceField := out.Elem().Field(arrayItemsField)
	sliceType := sliceField.Type()
	elemType := sliceType.Elem()
	if vals, ok := asArrayValues(v); ok {
		if vals == nil && isNilPointer(v) {
			return reflect.Zero(target)
		}
		sl := reflect.MakeSlice(sliceType, len(vals), len(vals))
		for i, x := range vals {
			sl.Index(i).Set(convertForField(x, elemType))
		}
		sliceField.Set(sl)
		return out
	}
	sl := reflect.MakeSlice(sliceType, 1, 1)
	sl.Index(0).Set(convertForField(v, elemType))
	sliceField.Set(sl)
	return out
}

func recordFromDynReflect(v Value, target reflect.Type) reflect.Value {
	if IsNullish(v) {
		return reflect.Zero(target)
	}
	if rv := reflect.ValueOf(v); rv.IsValid() && rv.Type().AssignableTo(target) {
		return rv.Convert(target)
	}
	valType := target.Elem().Field(1).Type.Elem()
	if o, ok := v.(*Object); ok && valType == valueType {
		out := reflect.New(target.Elem())
		out.Interface().(recordCoreProvider).recCore().obj = o
		return out
	}
	out := reflect.New(target.Elem())
	core := out.Interface().(recordCoreProvider).recCore()
	ks := ObjectKeysAny(v)
	if len(ks) > 0 {
		core.entries = make([]recEntry, 0, len(ks))
		if len(ks) > recSmallCap {
			core.index = make(map[string]int, len(ks))
		}
		for _, k := range ks {
			core.setKV(k, convertForField(GetProp(v, k), valType).Interface())
		}
	}
	switch v.(type) {
	case float64, string, bool:
		core.prim = v
		return out
	}
	core.fromArray = IsArray(v)
	if id := ObjectIdentity(v); id != nil {
		core.src = id
	} else if !core.fromArray {
		core.src = v
	}
	return out
}

// AsStruct converts a dynamic Value v into generated data struct *S (T),
// matching the former per-struct as_S helper. All pointer types share one
// GC shape in Go generics. The fast path stays tiny so Go can inline it.
func AsStruct[T Ordered](v Value) T {
	if s, ok := v.(T); ok {
		return s
	}
	if v == nil || v == Undefined || v == Null {
		var zero T
		return zero
	}
	return asStructSlow[T](v)
}

//go:noinline
func asStructSlow[T Ordered](v Value) T {
	var zero T
	if IsNullish(v) {
		return zero
	}
	return structFromDynReflect(v, reflect.TypeFor[T]()).Interface().(T)
}

//go:noinline
func structFromDynReflect(v Value, target reflect.Type) reflect.Value {
	if IsNullish(v) {
		return reflect.Zero(target)
	}
	if o, ok := v.(*Object); ok {
		return structFromObjectReflect(o, target)
	}
	// A falsy primitive asserted to an object type (false as Node) has no
	// properties of its own: return nil so it stays falsy. A truthy primitive
	// (or a string converted to a shape like { length: number } whose property
	// it actually has) still builds the struct below.
	switch x := v.(type) {
	case bool:
		if !x {
			return reflect.Zero(target)
		}
	case float64:
		if x == 0 || x != x {
			return reflect.Zero(target)
		}
	case *BigInt:
		if x == nil || x.V == nil || x.V.Sign() == 0 {
			return reflect.Zero(target)
		}
	}
	if rv := reflect.ValueOf(v); rv.IsValid() && rv.Type().AssignableTo(target) {
		return rv.Convert(target)
	}
	out := reflect.New(target.Elem())
	ord := out.Interface().(Ordered)
	_, decl := ord.XKeys()
	decl.init()
	if s, ok := v.(string); ok && s == "" {
		hasAny := false
		for _, name := range decl.names {
			if HasProp(v, name) {
				hasAny = true
				break
			}
		}
		if !hasAny {
			return reflect.Zero(target)
		}
	}
	sv := out.Elem()
	fillFieldsFromDyn(sv, decl, v)
	setStructHiReflect(sv, decl, 0xffff)
	rest := UndeclaredProps(v, ord)
	if rest != nil {
		if _, restIdx := structLayout(sv.Type(), len(decl.names)); restIdx >= 0 {
			sv.Field(restIdx).Set(reflect.ValueOf(rest))
		}
	}
	KeysFrom(ord, v)
	return out
}

func structFromObjectReflect(o *Object, target reflect.Type) reflect.Value {
	out := reflect.New(target.Elem())
	ord := out.Interface().(Ordered)
	keys, decl := ord.XKeys()
	decl.init()
	tmpl := emptyStructInfo(target, decl)
	if o.isEmpty() {
		if !tmpl.allZero {
			if tmpl.shareable {
				out.Elem().Set(tmpl.val)
			} else {
				fillFieldsFromDyn(out.Elem(), decl, o)
			}
		}
		return out
	}
	sv := out.Elem()
	if !tmpl.allZero {
		if !tmpl.shareable {
			fillFieldsFromDyn(sv, decl, o)
			setStructHiReflect(sv, decl, 0xffff)
			if rest := UndeclaredProps(o, ord); rest != nil {
				if _, restIdx := structLayout(sv.Type(), len(decl.names)); restIdx >= 0 {
					sv.Field(restIdx).Set(reflect.ValueOf(rest))
				}
			}
			*keys = decl.internKeys(o.keys, hasAllRequired(o.keys, decl))
			return out
		}
		sv.Set(tmpl.val)
	}
	// Populate only the keys present on o: O(len(o.keys)) instead of O(len(decl.names)),
	// writing declared fields via fastSet and undeclared keys directly into X_rest.
	a := any(ord)
	ef := (*eface)(unsafe.Pointer(&a))
	fieldBase, restIdx := -1, -1
	var rest *Object
	maxIdx := 0
	for i, k := range o.keys {
		var val Value
		if o.props == nil {
			val = o.inV[i]
		} else {
			val = o.props[k]
		}
		if idx, declared := decl.lookupIdx(k); declared {
			if idx > maxIdx {
				maxIdx = idx
			}
			if a, isAcc := val.(*accessorProp); isAcc {
				// A getter's value, as reading the property gives (a field
				// cannot stay an accessor).
				val = Undefined
				if a.get != nil {
					val = a.get()
				}
			}
			if decl.optional(idx) && decl.Opts[idx] == '2' && val == nil {
				val = Undefined
			}
			if !fastSet(ord, decl, ef, idx, val) {
				if fieldBase < 0 {
					fieldBase, restIdx = structLayout(sv.Type(), len(decl.names))
				}
				setFieldFromDyn(fieldVal(sv, decl.goFieldIdx(fieldBase, idx)), val)
			}
		} else {
			if rest == nil {
				rest = NewObject()
			}
			rest.Put(k, val)
		}
	}
	if maxIdx > 0 {
		if maxIdx > 0xffff {
			maxIdx = 0xffff
		}
		setStructHiReflect(sv, decl, uint16(maxIdx))
	}
	if rest != nil {
		if restIdx < 0 {
			_, restIdx = structLayout(sv.Type(), len(decl.names))
		}
		if restIdx >= 0 {
			sv.Field(restIdx).Set(reflect.ValueOf(rest))
		}
	}
	if len(o.keys) >= 2 || decl.numReq > 0 {
		*keys = decl.internKeys(o.keys, hasAllRequired(o.keys, decl))
	}
	return out
}

type emptyStructTmpl struct {
	allZero   bool
	shareable bool
	val       reflect.Value
}

var emptyStructInfoByType sync.Map // reflect.Type (*S) -> emptyStructTmpl

func emptyStructInfo(target reflect.Type, decl *FieldOrder) emptyStructTmpl {
	if v, ok := emptyStructInfoByType.Load(target); ok {
		return v.(emptyStructTmpl)
	}
	sv := reflect.New(target.Elem()).Elem()
	fillFieldsFromDyn(sv, decl, &Object{})
	fieldBase, _ := structLayout(sv.Type(), len(decl.names))
	allZero := true
	shareable := true
	for i := range decl.names {
		fv := sv.Field(decl.goFieldIdx(fieldBase, i))
		if !fv.IsZero() {
			allZero = false
			if !shareableField(fv) {
				shareable = false
				break
			}
		}
	}
	info := emptyStructTmpl{allZero: allZero, shareable: shareable}
	if !allZero && shareable {
		info.val = sv
	}
	emptyStructInfoByType.Store(target, info)
	return info
}

func shareableField(fv reflect.Value) bool {
	switch fv.Kind() {
	case reflect.Float64, reflect.Bool, reflect.String:
		return true
	case reflect.Interface:
		switch fv.Elem().Kind() {
		case reflect.Float64, reflect.Bool, reflect.String:
			return true
		}
		return fv.Elem().Type() == reflect.TypeOf(Undefined) || fv.Elem().Type() == reflect.TypeOf(Null)
	}
	return false
}

// setStructHiReflect sets the X_hi high-water mark field on sv when present.
func setStructHiReflect(sv reflect.Value, decl *FieldOrder, v uint16) {
	fieldBase, _ := structLayout(sv.Type(), len(decl.names))
	hiIdx := fieldBase + len(decl.names)
	if hiIdx < sv.NumField() && sv.Type().Field(hiIdx).Name == "X_hi" {
		sv.Field(hiIdx).SetUint(uint64(v))
	}
}

// fillFieldsFromDyn sets each declared field of struct sv from v's property.
func fillFieldsFromDyn(sv reflect.Value, decl *FieldOrder, v Value) {
	fieldBase, _ := structLayout(sv.Type(), len(decl.names))
	for i, name := range decl.names {
		if decl.optional(i) && decl.Opts[i] == '2' && !HasProp(v, name) {
			continue
		}
		fv := fieldVal(sv, decl.goFieldIdx(fieldBase, i))
		val := GetProp(v, name)
		if decl.optional(i) && decl.Opts[i] == '2' && val == nil {
			val = Undefined
		}
		setFieldFromDyn(fv, val)
	}
}

// isEmpty reports o having no properties, string- or symbol-keyed.
func (o *Object) isEmpty() bool {
	return len(o.keys) == 0 && len(o.props) == 0 && (o.syms == nil || len(*o.syms) == 0)
}
