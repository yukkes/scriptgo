package rt

import "math"

// DeepEqual is Node's isDeepStrictEqual (strict) or the loose deepEqual
// of node:assert: the same primitives (NaN equals NaN; loosely, == equal
// ones), arrays of equal elements, Maps and Sets of equal entries, Dates of
// the same time, RegExps of the same source and flags, and objects with
// the same own enumerable properties of equal values, compared through
// cycles.
func DeepEqual(a, b Value, strict bool) bool {
	return DeepEqualOpts(a, b, DeepOpts{Strict: strict})
}

// DeepOpts tune DeepEqualOpts for test frameworks.
type DeepOpts struct {
	Strict bool
	// IgnoreUndefined treats a property holding undefined as absent
	// (vitest's toEqual).
	IgnoreUndefined bool
	// Custom decides a pair first when it returns ok (asymmetric matchers).
	Custom func(a, b Value) (equal, ok bool)
}

// DeepEqualOpts is DeepEqual with options.
func DeepEqualOpts(a, b Value, o DeepOpts) bool {
	return deepEq(a, b, &o, map[[2]any]bool{})
}

func deepEq(a, b Value, o *DeepOpts, seen map[[2]any]bool) bool {
	strict := o.Strict
	a, b = asArrayView(unwrapOpt(a)), asArrayView(unwrapOpt(b))
	if o.Custom != nil {
		if eq, ok := o.Custom(a, b); ok {
			return eq
		}
	}
	if isNilPointer(a) {
		a = Undefined
	}
	if isNilPointer(b) {
		b = Undefined
	}
	if a == nil {
		a = Undefined
	}
	if b == nil {
		b = Undefined
	}
	if x, ok := a.(*BigInt); ok {
		y, ok := b.(*BigInt)
		return ok && x != nil && y != nil && x.V.Cmp(y.V) == 0
	}
	if x, ok := a.(float64); ok {
		if y, ok := b.(float64); ok {
			if math.IsNaN(x) && math.IsNaN(y) {
				return true
			}
			if strict && x == 0 && y == 0 {
				return math.Signbit(x) == math.Signbit(y)
			}
			return x == y
		}
	}
	if isPrimitive(a) || isPrimitive(b) {
		if strict {
			return StrictEquals(a, b)
		}
		return LooseEquals(a, b)
	}
	if StrictEquals(a, b) {
		return true
	}
	key := [2]any{a, b}
	if seen[key] {
		return true
	}
	seen[key] = true
	switch x := a.(type) {
	case *Date:
		y, ok := b.(*Date)
		return ok && (x.GetTime() == y.GetTime() || math.IsNaN(x.GetTime()) && math.IsNaN(y.GetTime()))
	case *RegExp:
		y, ok := b.(*RegExp)
		return ok && ToString(x) == ToString(y)
	case *Bytes:
		y, ok := b.(*Bytes)
		return ok && string(x.Data) == string(y.Data)
	}
	if xa, ok := a.(arrayLike); ok {
		ya, ok := b.(arrayLike)
		if !ok {
			return false
		}
		xs, ys := xa.inspectValues(), ya.inspectValues()
		if len(xs) != len(ys) {
			return false
		}
		for i := range xs {
			if !deepEq(xs[i], ys[i], o, seen) {
				return false
			}
		}
		return true
	}
	if _, ok := b.(arrayLike); ok {
		return false
	}
	if xm, ok := a.(mapLike); ok {
		ym, ok := b.(mapLike)
		if !ok {
			return false
		}
		xk, xv := xm.inspectEntries()
		yk, yv := ym.inspectEntries()
		if len(xk) != len(yk) {
			return false
		}
	outer:
		for i := range xk {
			for j := range yk {
				if deepEq(xk[i], yk[j], o, seen) && deepEq(xv[i], yv[j], o, seen) {
					continue outer
				}
			}
			return false
		}
		return true
	}
	if xs, ok := a.(interface{ inspectSet() []Value }); ok {
		ys, ok := b.(interface{ inspectSet() []Value })
		if !ok {
			return false
		}
		xv, yv := xs.inspectSet(), ys.inspectSet()
		if len(xv) != len(yv) {
			return false
		}
	outerSet:
		for _, v := range xv {
			for _, w := range yv {
				if deepEq(v, w, o, seen) {
					continue outerSet
				}
			}
			return false
		}
		return true
	}
	if TypeOf(a) == "function" || TypeOf(b) == "function" {
		return false
	}
	if strict {
		_, ea := ErrorOf(a)
		_, eb := ErrorOf(b)
		if ea != eb {
			return false
		}
	}
	ka, kb := ObjectKeysAny(a), ObjectKeysAny(b)
	// Undefined-valued fields of a struct are absent; of an object, present.
	ka, kb = definedKeys(a, ka, o.IgnoreUndefined), definedKeys(b, kb, o.IgnoreUndefined)
	if len(ka) != len(kb) {
		return false
	}
	has := make(map[string]bool, len(kb))
	for _, k := range kb {
		has[k] = true
	}
	for _, k := range ka {
		if !has[k] || !deepEq(GetProp(a, k), GetProp(b, k), o, seen) {
			return false
		}
	}
	if e, ok := ErrorOf(a); ok {
		if f, ok := ErrorOf(b); ok && (e.Message != f.Message || e.Name != f.Name) {
			return false
		}
	}
	return true
}

// definedKeys drops the keys of v whose value is undefined when v is not a
// plain object (a struct cannot tell an absent field from an undefined one).
func definedKeys(v Value, ks []string, always bool) []string {
	if _, ok := v.(*Object); ok && !always {
		return ks
	}
	out := ks[:0:0]
	for _, k := range ks {
		if !IsUndefined(GetProp(v, k)) {
			out = append(out, k)
		}
	}
	return out
}

func isPrimitive(v Value) bool {
	switch v.(type) {
	case nil, UndefinedType, NullType, bool, float64, string, *BigInt, *Symbol:
		return true
	}
	return false
}
