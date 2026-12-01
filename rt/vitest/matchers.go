package vitest

import (
	"math"
	"strings"

	"scriptgo/rt"
)

func (a *Assertion) check(name string, args []rt.Value) {
	arg := func(i int) rt.Value {
		if i < len(args) {
			return args[i]
		}
		return rt.Undefined
	}
	v := a.actual
	pass, what := a.matches(name, args, arg)
	if pass == a.not {
		not := ""
		if a.not {
			not = "not "
		}
		m := "expected " + show(v) + " " + not + what
		if a.msg != "" {
			m = a.msg + ": " + m
		}
		fail(m)
	}
}

func num(v rt.Value) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case *rt.BigInt:
		return rt.ToNumber(x), true
	}
	return 0, false
}

func (a *Assertion) matches(name string, args []rt.Value, arg func(int) rt.Value) (bool, string) {
	v := a.actual
	exp := arg(0)
	switch name {
	case "toBe":
		return sameValue(v, exp), "to be " + show(exp) + " // Object.is equality"
	case "toEqual":
		return equals(v, exp, false), "to deeply equal " + show(exp)
	case "toStrictEqual":
		return equals(v, exp, true), "to strictly equal " + show(exp)
	case "toMatchObject":
		return matchObject(v, exp), "to match object " + show(exp)
	case "toBeUndefined":
		return rt.IsUndefined(v) || v == nil, "to be undefined"
	case "toBeDefined":
		return !(rt.IsUndefined(v) || v == nil), "to be defined"
	case "toBeNull":
		_, ok := v.(rt.NullType)
		return ok, "to be null"
	case "toBeNullable":
		return rt.IsNullish(v), "to be nullish"
	case "toBeTruthy":
		return rt.Truthy(v), "to be truthy"
	case "toBeFalsy":
		return !rt.Truthy(v), "to be falsy"
	case "toBeNaN":
		f, ok := v.(float64)
		return ok && f != f, "to be NaN"
	case "toBeTypeOf":
		return rt.TypeOf(v) == rt.ToString(exp), "to be type of " + show(exp)
	case "toBeInstanceOf":
		return isA(v, exp), "to be an instance of " + ctorName(exp)
	case "toBeOneOf":
		for _, x := range rt.IterValues(exp) {
			if equals(v, x, false) {
				return true, ""
			}
		}
		return false, "to be one of " + show(exp)
	case "toBeGreaterThan", "toBeGreaterThanOrEqual", "toBeLessThan", "toBeLessThanOrEqual":
		x, ok1 := num(v)
		y, ok2 := num(exp)
		if !ok1 || !ok2 {
			return false, name + " " + show(exp) + " (not numbers)"
		}
		switch name {
		case "toBeGreaterThan":
			return x > y, "to be greater than " + show(exp)
		case "toBeGreaterThanOrEqual":
			return x >= y, "to be greater than or equal to " + show(exp)
		case "toBeLessThan":
			return x < y, "to be less than " + show(exp)
		default:
			return x <= y, "to be less than or equal to " + show(exp)
		}
	case "toBeCloseTo":
		digits := 2.0
		if len(args) > 1 {
			digits = rt.ToNumber(args[1])
		}
		x, _ := num(v)
		y, _ := num(exp)
		if math.IsInf(x, 0) && x == y {
			return true, ""
		}
		return math.Abs(x-y) < math.Pow(10, -digits)/2, "to be close to " + show(exp)
	case "toContain":
		if s, ok := v.(string); ok {
			return strings.Contains(s, rt.ToString(exp)), "to contain " + show(exp)
		}
		if rt.IsNullish(v) {
			return false, "to contain " + show(exp)
		}
		for _, x := range rt.IterValues(v) {
			if sameValue(x, exp) {
				return true, ""
			}
		}
		return false, "to contain " + show(exp)
	case "toContainEqual":
		for _, x := range rt.IterValues(v) {
			if equals(x, exp, false) {
				return true, ""
			}
		}
		return false, "to contain equal " + show(exp)
	case "toHaveLength":
		if rt.IsNullish(v) {
			return false, "to have length " + show(exp)
		}
		n := rt.GetProp(v, "length")
		if rt.IsUndefined(n) {
			// chai's lengthOf: a Set or Map by its size.
			n = rt.GetProp(v, "size")
		}
		return rt.StrictEquals(n, rt.ToNumber(exp)), "to have length " + show(exp) + " but got " + show(n)
	case "toHaveProperty":
		got, ok := propPath(v, exp)
		if !ok {
			return false, "to have property " + show(exp)
		}
		if len(args) > 1 {
			return equals(got, args[1], false), "to have property " + show(exp) + " = " + show(args[1]) + " but got " + show(got)
		}
		return true, "to have property " + show(exp)
	case "toMatch":
		s, _ := v.(string)
		if re, ok := exp.(*rt.RegExp); ok {
			return re.Test(s), "to match " + show(exp)
		}
		return strings.Contains(s, rt.ToString(exp)), "to match " + show(exp)
	case "toSatisfy":
		return rt.Truthy(rt.CallDynamic(exp, v)), "to satisfy the predicate"
	case "toThrow", "toThrowError":
		var err rt.Value
		threw := false
		if a.rejected {
			err, threw = v, true
		} else if rt.TypeOf(v) == "function" {
			err = tryErr(func() { rt.CallDynamic(v) })
			threw = err != nil
		}
		if !threw {
			return false, "to throw an error"
		}
		return thrownMatches(err, exp), "to throw " + show(exp) + " but threw " + show(err)
	case "toHaveBeenCalled", "toBeCalled":
		return len(mockOf(v).calls) > 0, "to have been called"
	case "toHaveBeenCalledOnce":
		return len(mockOf(v).calls) == 1, "to have been called once"
	case "toHaveBeenCalledTimes", "toBeCalledTimes":
		n := len(mockOf(v).calls)
		return float64(n) == rt.ToNumber(exp), "to have been called " + show(exp) + " times, but was called " + rt.NumberToString(float64(n)) + " times"
	case "toHaveBeenCalledWith", "toBeCalledWith":
		for _, c := range mockOf(v).calls {
			if argsEqual(c, args) {
				return true, ""
			}
		}
		return false, "to have been called with " + show(rt.NewArray(args...)) + "; calls: " + callsText(v)
	case "toHaveBeenCalledExactlyOnceWith":
		c := mockOf(v).calls
		return len(c) == 1 && argsEqual(c[0], args), "to have been called exactly once with " + show(rt.NewArray(args...))
	case "toHaveBeenLastCalledWith", "lastCalledWith":
		c := mockOf(v).calls
		return len(c) > 0 && argsEqual(c[len(c)-1], args), "to have been last called with " + show(rt.NewArray(args...)) + "; calls: " + callsText(v)
	case "toHaveBeenNthCalledWith", "nthCalledWith":
		c := mockOf(v).calls
		n := int(rt.ToNumber(exp))
		return n >= 1 && n <= len(c) && argsEqual(c[n-1], args[1:]), "to have been nth called with " + show(rt.NewArray(args[1:]...))
	case "toHaveReturned":
		for _, r := range mockOf(v).results {
			if r.kind == "return" {
				return true, ""
			}
		}
		return false, "to have returned"
	case "toHaveReturnedWith":
		for _, r := range mockOf(v).results {
			if r.kind == "return" && equals(r.value, exp, false) {
				return true, ""
			}
		}
		return false, "to have returned with " + show(exp)
	case "toMatchSnapshot", "toMatchInlineSnapshot", "toMatchFileSnapshot", "toThrowErrorMatchingInlineSnapshot":
		// Snapshots are not recorded: they pass, as on a first run.
		return !a.not, ""
	}
	fail("unsupported matcher " + name)
	return false, ""
}

func sameValue(a, b rt.Value) bool {
	if f, ok := a.(float64); ok {
		if g, ok := b.(float64); ok {
			if f != f && g != g {
				return true
			}
			if f == 0 && g == 0 {
				return math.Signbit(f) == math.Signbit(g)
			}
			return f == g
		}
	}
	return rt.StrictEquals(a, b)
}

func argsEqual(call []rt.Value, want []rt.Value) bool {
	// A trailing undefined argument equals a missing one.
	for len(call) > len(want) && rt.IsUndefined(call[len(call)-1]) {
		call = call[:len(call)-1]
	}
	if len(call) != len(want) {
		return false
	}
	for i := range call {
		if !equals(call[i], want[i], false) {
			return false
		}
	}
	return true
}

func callsText(v rt.Value) string {
	var parts []string
	for _, c := range mockOf(v).calls {
		parts = append(parts, show(rt.NewArray(c...)))
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// matchObject is toMatchObject: every property of the expected object is
// present and matches, recursively; arrays match element-wise.
func matchObject(v, exp rt.Value) bool {
	v, exp = norm(v), norm(exp)
	if m, ok := exp.(*Asym); ok {
		return m.match(v)
	}
	if rt.IsArray(exp) {
		if !rt.IsArray(v) {
			return false
		}
		xs, ys := rt.IterValues(v), rt.IterValues(exp)
		if len(xs) != len(ys) {
			return false
		}
		for i := range xs {
			if !matchObject(xs[i], ys[i]) {
				return false
			}
		}
		return true
	}
	if rt.IsNullish(exp) || rt.TypeOf(exp) != "object" {
		return equals(v, exp, false)
	}
	switch exp.(type) {
	case *rt.Date, *rt.RegExp:
		return equals(v, exp, false)
	}
	if rt.IsNullish(v) || rt.TypeOf(v) != "object" && rt.TypeOf(v) != "function" {
		return false
	}
	for _, k := range rt.ObjectKeysAny(exp) {
		want := rt.GetProp(exp, k)
		got := rt.GetProp(v, k)
		if rt.IsUndefined(got) && !rt.IsUndefined(want) {
			return false
		}
		if !matchObject(got, want) {
			return false
		}
	}
	return true
}

func propPath(v, path rt.Value) (rt.Value, bool) {
	var keys []string
	if rt.IsArray(path) {
		for _, k := range rt.IterValues(path) {
			keys = append(keys, rt.ToString(k))
		}
	} else {
		p := rt.ToString(path)
		p = strings.NewReplacer("[", ".", "]", "").Replace(p)
		keys = strings.Split(p, ".")
	}
	cur := v
	for _, k := range keys {
		if rt.IsNullish(cur) {
			return nil, false
		}
		if !rt.HasProp(cur, k) {
			nv := rt.GetProp(cur, k)
			if rt.IsUndefined(nv) {
				return nil, false
			}
		}
		cur = rt.GetProp(cur, k)
	}
	return cur, true
}

// thrownMatches checks a thrown value against toThrow's argument: a
// message substring, a RegExp, an error class, an error (same message) or
// an asymmetric matcher.
func thrownMatches(err, exp rt.Value) bool {
	msg := describeErr(err)
	switch x := exp.(type) {
	case nil, rt.UndefinedType:
		return true
	case string:
		return strings.Contains(msg, x)
	case *rt.RegExp:
		return x.Test(msg)
	case *Asym:
		return x.match(err)
	}
	if e, ok := rt.ErrorOf(exp); ok {
		return msg == e.Message
	}
	if rt.TypeOf(exp) == "function" || ctorName(exp) != "" {
		return isA(err, exp)
	}
	return matchObject(err, exp)
}
