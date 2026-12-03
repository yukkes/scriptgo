package rt

// Generated object structs declare the properties of one TypeScript type. A
// JavaScript object keeps every property it has whatever type it is seen
// as, so each struct also carries X_rest: the properties its type does not
// declare. Conversions between struct types and from dynamic values fill
// it, GetField/SetField/InspectFields read and write it, and a later
// conversion to a wider type gets those properties back.

// UndeclaredProps collects the own properties of src that dst does not declare.
//
//go:noinline
func UndeclaredProps(src Value, dst Value) *Object {
	var rest *Object
	hasDeclared := func(k string) bool {
		if ord, ok := dst.(Ordered); ok {
			_, decl := ord.XKeys()
			decl.init()
			_, has := decl.index[k]
			return has
		}
		if f, ok := dst.(Fields); ok {
			_, has := f.GetField(k)
			return has
		}
		return false
	}
	add := func(k string, v Value) {
		if hasDeclared(k) {
			return
		}
		if rest == nil {
			rest = NewObject()
		}
		rest.Put(k, v)
	}
	switch x := src.(type) {
	case *Object:
		for _, k := range x.keys {
			add(k, x.Get(k))
		}
	case interface{ inspectRecord() ([]string, []Value) }:
		ks, vs := x.inspectRecord()
		for i, k := range ks {
			add(k, vs[i])
		}
	case Inspectable:
		_, ks, vs := x.InspectFields()
		for i, k := range ks {
			add(k, vs[i])
		}
	case Ordered:
		_, ks, vs := structInspect(x)
		for i, k := range ks {
			add(k, vs[i])
		}
	}
	return rest
}

// RestGet reads an undeclared property.
//
//go:noinline
func RestGet(rest *Object, name string) (Value, bool) {
	if rest == nil || !rest.Has(name) {
		return nil, false
	}
	return rest.Get(name), true
}

// RestPut stores an undeclared property, creating the bag on first use.
//
//go:noinline
func RestPut(rest *Object, name string, v Value) *Object {
	if rest == nil {
		rest = NewObject()
	}
	rest.Put(name, v)
	return rest
}

// AppendRest appends the undeclared properties for InspectFields.
//
//go:noinline
func AppendRest(rest *Object, ks []string, vs []Value) ([]string, []Value) {
	if rest == nil {
		return ks, vs
	}
	for _, k := range rest.keys {
		v := rest.Get(k)
		if v == Undefined {
			continue
		}
		ks = append(ks, k)
		vs = append(vs, v)
	}
	return ks, vs
}

// RestPutDefined is RestPut for a property copied from a declared field of
// another struct type: an absent optional (undefined or a nil pointer) is
// not a property.
//
//go:noinline
func RestPutDefined(rest *Object, name string, v Value) *Object {
	if v == nil || v == Undefined || isNilPointer(v) {
		return rest
	}
	return RestPut(rest, name, v)
}

// CopyRest gives dst the undeclared properties of a struct of another type:
// those dst declares go to its fields, the others to its own X_rest.
//
//go:noinline
func CopyRest(rest *Object, dst Value) {
	if rest == nil {
		return
	}
	if ord, ok := dst.(Ordered); ok {
		for _, k := range rest.keys {
			structSetField(ord, k, rest.Get(k))
		}
		return
	}
	if f, ok := dst.(Fields); ok {
		for _, k := range rest.keys {
			f.SetField(k, rest.Get(k))
		}
	}
}

// MergeRest is a new bag with the properties of a, then those of b.
//
//go:noinline
func MergeRest(a, b *Object) *Object {
	if a == nil && b == nil {
		return nil
	}
	out := NewObject()
	for _, o := range []*Object{a, b} {
		if o == nil {
			continue
		}
		for _, k := range o.keys {
			out.Put(k, o.Get(k))
		}
	}
	return out
}
