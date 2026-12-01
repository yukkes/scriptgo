// Package assert is node:assert (and, with strict comparisons, the strict
// assertion mode).
package assert

import (
	"scriptgo/rt"
)

// AssertionError is thrown by a failed assertion.
func fail(msg []rt.Value, def string, actual, expected rt.Value, op string) {
	m := def
	if len(msg) > 0 && !rt.IsNullish(msg[0]) {
		if _, ok := rt.ErrorOf(msg[0]); ok {
			rt.Throw(msg[0])
		}
		m = rt.ToString(msg[0])
	}
	e := rt.NewError(m)
	e.Name = "AssertionError"
	e.Code = "ERR_ASSERTION"
	e.SetField("actual", actual)
	e.SetField("expected", expected)
	e.SetField("operator", op)
	rt.Throw(e)
}

func show(v rt.Value) string { return rt.Inspect(v) }

// Default is assert(value, message): assert.ok.
func Default(val rt.Value, msg ...rt.Value) { Ok(val, msg...) }

func Ok(val rt.Value, msg ...rt.Value) {
	if !rt.Truthy(val) {
		fail(msg, "The expression evaluated to a falsy value:\n\n  assert.ok("+show(val)+")\n", val, true, "==")
	}
}

func Equal(actual, expected rt.Value, msg ...rt.Value) {
	if !rt.LooseEquals(actual, expected) && !(isNaN(actual) && isNaN(expected)) {
		fail(msg, show(actual)+" == "+show(expected), actual, expected, "==")
	}
}

func NotEqual(actual, expected rt.Value, msg ...rt.Value) {
	if rt.LooseEquals(actual, expected) || isNaN(actual) && isNaN(expected) {
		fail(msg, show(actual)+" != "+show(expected), actual, expected, "!=")
	}
}

func StrictEqual(actual, expected rt.Value, msg ...rt.Value) {
	if !sameValue(actual, expected) {
		fail(msg, "Expected values to be strictly equal:\n\n"+show(actual)+" !== "+show(expected)+"\n", actual, expected, "strictEqual")
	}
}

func NotStrictEqual(actual, expected rt.Value, msg ...rt.Value) {
	if sameValue(actual, expected) {
		fail(msg, "Expected \"actual\" to be strictly unequal to: "+show(expected), actual, expected, "notStrictEqual")
	}
}

func DeepEqual(actual, expected rt.Value, msg ...rt.Value) {
	if !rt.DeepEqual(actual, expected, false) {
		fail(msg, "Expected values to be loosely deep-equal:\n\n"+show(actual)+"\n\nshould loosely deep-equal\n\n"+show(expected), actual, expected, "deepEqual")
	}
}

func NotDeepEqual(actual, expected rt.Value, msg ...rt.Value) {
	if rt.DeepEqual(actual, expected, false) {
		fail(msg, "\"actual\" deepEqual \"expected\"", actual, expected, "notDeepEqual")
	}
}

func DeepStrictEqual(actual, expected rt.Value, msg ...rt.Value) {
	if !rt.DeepEqual(actual, expected, true) {
		fail(msg, "Expected values to be strictly deep-equal:\n+ actual - expected\n\n+ "+show(actual)+"\n- "+show(expected), actual, expected, "deepStrictEqual")
	}
}

func NotDeepStrictEqual(actual, expected rt.Value, msg ...rt.Value) {
	if rt.DeepEqual(actual, expected, true) {
		fail(msg, "Expected \"actual\" not to be strictly deep-equal to: "+show(expected), actual, expected, "notDeepStrictEqual")
	}
}

func Fail(msg ...rt.Value) {
	if len(msg) == 0 || rt.IsNullish(msg[0]) {
		fail(nil, "Failed", rt.Undefined, rt.Undefined, "fail")
	}
	fail(msg, "Failed", rt.Undefined, rt.Undefined, "fail")
}

func IfError(v rt.Value) {
	if !rt.IsNullish(v) {
		rt.Throw(v)
	}
}

func Match(s, re rt.Value, msg ...rt.Value) {
	r, ok := re.(*rt.RegExp)
	str, isStr := s.(string)
	if !ok || !isStr || !r.Test(str) {
		fail(msg, "The input did not match the regular expression "+rt.ToString(re)+". Input:\n\n"+show(s)+"\n", s, re, "match")
	}
}

func DoesNotMatch(s, re rt.Value, msg ...rt.Value) {
	r, ok := re.(*rt.RegExp)
	str, isStr := s.(string)
	if !ok || !isStr || r.Test(str) {
		fail(msg, "The input was expected to not match the regular expression "+rt.ToString(re)+". Input:\n\n"+show(s)+"\n", s, re, "doesNotMatch")
	}
}

func isNaN(v rt.Value) bool { f, ok := v.(float64); return ok && f != f }

// thrown calls fn and returns what it throws.
func thrown(fn rt.Value) (rt.Value, bool) {
	var got rt.Value
	threw := false
	rt.Try(func() { rt.CallDynamic(fn) }, func(e rt.Value) { got, threw = e, true }, nil)
	return got, threw
}

// matches checks a thrown value against assert.throws' expected argument:
// a RegExp tested on its string, a validation function or error class, or
// an object whose properties it must have.
func matches(err, expected rt.Value, msg []rt.Value) {
	switch x := expected.(type) {
	case nil, rt.UndefinedType:
		return
	case *rt.RegExp:
		s := rt.ToString(err)
		if e, ok := rt.ErrorOf(err); ok {
			s = e.Name + ": " + e.Message
		}
		if !x.Test(s) {
			fail(msg, "The input did not match the regular expression "+rt.ToString(x)+". Input:\n\n"+show(s)+"\n", err, expected, "throws")
		}
		return
	case string:
		return // the message argument in its place
	}
	if rt.TypeOf(expected) == "function" {
		if r := rt.CallDynamic(expected, err); r != true {
			fail(msg, "The validation function is expected to return \"true\". Received "+show(r), err, expected, "throws")
		}
		return
	}
	for _, k := range rt.ObjectKeysAny(expected) {
		want, got := rt.GetProp(expected, k), rt.GetProp(err, k)
		if re, ok := want.(*rt.RegExp); ok {
			if s, ok := got.(string); ok && re.Test(s) {
				continue
			}
		} else if rt.DeepEqual(got, want, true) {
			continue
		}
		fail(msg, "Expected values to be strictly deep-equal:\n+ actual - expected\n\n  "+k+": "+show(got)+" !== "+show(want), err, expected, "throws")
	}
}

func messageArgs(expected rt.Value, msg []rt.Value) []rt.Value {
	if s, ok := expected.(string); ok && len(msg) == 0 {
		return []rt.Value{s}
	}
	return msg
}

func Throws(fn rt.Value, expected ...rt.Value) {
	var exp rt.Value = rt.Undefined
	var msg []rt.Value
	if len(expected) > 0 {
		exp, msg = expected[0], expected[1:]
	}
	err, threw := thrown(fn)
	if !threw {
		fail(messageArgs(exp, msg), "Missing expected exception.", rt.Undefined, exp, "throws")
	}
	matches(err, exp, msg)
}

func DoesNotThrow(fn rt.Value, rest ...rt.Value) {
	if err, threw := thrown(fn); threw {
		fail(rest, "Got unwanted exception.\nActual message: \""+rt.ToString(rt.GetProp(err, "message"))+"\"", err, rt.Undefined, "doesNotThrow")
	}
}

// settle awaits a promise (or the promise a function returns).
func settle(v rt.Value) (rt.Value, bool) {
	if rt.TypeOf(v) == "function" {
		var res rt.Value
		var threw bool
		var err rt.Value
		rt.Try(func() { res = rt.CallDynamic(v) }, func(e rt.Value) { err, threw = e, true }, nil)
		if threw {
			return err, true
		}
		v = res
	}
	var err rt.Value
	threw := false
	rt.Try(func() { rt.AwaitValue(v) }, func(e rt.Value) { err, threw = e, true }, nil)
	return err, threw
}

func Rejects(v rt.Value, expected ...rt.Value) *rt.Promise[rt.Void] {
	return rt.RunAsyncVoid(func() {
		var exp rt.Value = rt.Undefined
		var msg []rt.Value
		if len(expected) > 0 {
			exp, msg = expected[0], expected[1:]
		}
		err, threw := settle(v)
		if !threw {
			fail(messageArgs(exp, msg), "Missing expected rejection.", rt.Undefined, exp, "rejects")
		}
		matches(err, exp, msg)
	})
}

func DoesNotReject(v rt.Value, rest ...rt.Value) *rt.Promise[rt.Void] {
	return rt.RunAsyncVoid(func() {
		if err, threw := settle(v); threw {
			fail(rest, "Got unwanted rejection.\nActual message: \""+rt.ToString(rt.GetProp(err, "message"))+"\"", err, rt.Undefined, "doesNotReject")
		}
	})
}

// Strict is assert.strict: the same functions with strict comparisons.
var Strict = rt.NewObject(
	"ok", Ok, "equal", StrictEqual, "notEqual", NotStrictEqual,
	"strictEqual", StrictEqual, "notStrictEqual", NotStrictEqual,
	"deepEqual", DeepStrictEqual, "notDeepEqual", NotDeepStrictEqual,
	"deepStrictEqual", DeepStrictEqual, "notDeepStrictEqual", NotDeepStrictEqual,
	"throws", Throws, "doesNotThrow", DoesNotThrow, "rejects", Rejects, "doesNotReject", DoesNotReject,
	"match", Match, "doesNotMatch", DoesNotMatch, "fail", Fail, "ifError", IfError,
)

// sameValue is Object.is.
func sameValue(a, b rt.Value) bool {
	if isNaN(a) && isNaN(b) {
		return true
	}
	if x, ok := a.(float64); ok {
		if y, ok := b.(float64); ok && x == 0 && y == 0 {
			return (1/x > 0) == (1/y > 0)
		}
	}
	return rt.StrictEquals(a, b)
}
