package vitest

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"

	"scriptgo/rt"
)

// Assertion is expect(actual), with .not, .resolves and .rejects.
type Assertion struct {
	actual rt.Value
	not    bool
	mode   string // "", "resolves", "rejects"
	msg    string
	// rejected: actual is a rejection reason (toThrow checks it directly).
	rejected bool
}

// ExpectFn is expect: callable, with expect.objectContaining & co.
type ExpectFn func(args ...rt.Value) rt.Value

// Expect is the expect export.
var Expect ExpectFn = newAssertion

func (f ExpectFn) Call(args ...rt.Value) rt.Value { return f(args...) }

func newAssertion(args ...rt.Value) rt.Value {
	a := &Assertion{actual: rt.Undefined}
	if len(args) > 0 {
		a.actual = norm(args[0])
	}
	if len(args) > 1 {
		if s, ok := args[1].(string); ok {
			a.msg = s
		}
	}
	return a
}
func (ExpectFn) GetField(name string) (rt.Value, bool) {
	if name == "not" {
		return notAsym{}, true
	}
	return nil, false
}
func (ExpectFn) SetField(string, rt.Value) bool { return false }
func (ExpectFn) HasMethod(name string) bool {
	switch name {
	case "objectContaining", "arrayContaining", "stringContaining", "stringMatching", "any", "anything",
		"soft", "poll", "assertions", "hasAssertions", "closeTo", "unreachable":
		return true
	}
	return false
}
func (e ExpectFn) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	arg := rt.Value(rt.Undefined)
	if len(args) > 0 {
		arg = args[0]
	}
	switch name {
	case "soft":
		return e.Call(args...), true
	case "assertions", "hasAssertions":
		return rt.Undefined, true
	case "unreachable":
		fail("expected not to be reached")
	case "poll":
		return &Assertion{actual: &poll{fn: arg}}, true
	case "closeTo":
		digits := 2.0
		if len(args) > 1 {
			digits = rt.ToNumber(args[1])
		}
		return &Asym{kind: "closeTo", sample: arg, digits: digits}, true
	}
	return &Asym{kind: name, sample: arg}, true
}

// poll is expect.poll(fn): the matcher retries fn until it passes.
type poll struct{ fn rt.Value }

// Asym is an asymmetric matcher (expect.objectContaining(...) and co.),
// optionally negated (expect.not.objectContaining).
type Asym struct {
	kind   string
	sample rt.Value
	digits float64
	not    bool
}

func (m *Asym) GetField(string) (rt.Value, bool) { return nil, false }
func (m *Asym) SetField(string, rt.Value) bool   { return false }

func (m *Asym) match(v rt.Value) bool {
	r := m.match1(v)
	if m.not {
		return !r
	}
	return r
}

func (m *Asym) match1(v rt.Value) bool {
	switch m.kind {
	case "anything":
		return !rt.IsNullish(v)
	case "any":
		return isA(v, m.sample)
	case "stringContaining":
		s, ok := v.(string)
		return ok && strings.Contains(s, rt.ToString(m.sample))
	case "stringMatching":
		s, ok := v.(string)
		if !ok {
			return false
		}
		if re, ok := m.sample.(*rt.RegExp); ok {
			return re.Test(s)
		}
		return strings.Contains(s, rt.ToString(m.sample))
	case "objectContaining":
		if rt.IsNullish(v) {
			return false
		}
		for _, k := range rt.ObjectKeysAny(m.sample) {
			if !rt.HasProp(v, k) && rt.IsUndefined(rt.GetProp(v, k)) && !rt.IsUndefined(rt.GetProp(m.sample, k)) {
				return false
			}
			if !equals(rt.GetProp(v, k), rt.GetProp(m.sample, k), false) {
				return false
			}
		}
		return true
	case "arrayContaining":
		if !rt.IsArray(v) {
			return false
		}
		have := rt.IterValues(v)
	outer:
		for _, want := range rt.IterValues(m.sample) {
			for _, h := range have {
				if equals(h, want, false) {
					continue outer
				}
			}
			return false
		}
		return true
	case "closeTo":
		n, ok := v.(float64)
		return ok && math.Abs(n-rt.ToNumber(m.sample)) < math.Pow(10, -m.digits)/2
	}
	return false
}

// isA is expect.any(ctor) and toBeInstanceOf: String, Number, Boolean,
// Function, Object, Array, Error classes, or a program class.
func isA(v, ctor rt.Value) bool {
	name := ctorName(ctor)
	switch name {
	case "String":
		_, ok := v.(string)
		return ok
	case "Number":
		_, ok := v.(float64)
		return ok
	case "Boolean":
		_, ok := v.(bool)
		return ok
	case "Function":
		return rt.TypeOf(v) == "function"
	case "Array":
		return rt.IsArray(v)
	case "Object":
		return !rt.IsNullish(v) && rt.TypeOf(v) == "object" || rt.TypeOf(v) == "function"
	case "Date":
		_, ok := v.(*rt.Date)
		return ok
	case "RegExp":
		_, ok := v.(*rt.RegExp)
		return ok
	case "Map", "Set", "Promise", "Uint8Array", "BigInt", "Symbol":
		return strings.HasPrefix(classOf(v), name)
	case "Error":
		_, ok := rt.ErrorOf(v)
		return ok
	case "AbortSignal":
		_, ok := v.(*rt.AbortSignal)
		return ok
	case "AbortController":
		_, ok := v.(*rt.AbortController)
		return ok
	}
	if strings.HasSuffix(name, "Error") {
		if e, ok := rt.ErrorOf(v); ok {
			return e.Name == name || classOf(v) == name
		}
	}
	if name != "" && classOf(v) == name {
		return true
	}
	// A program class's constructor function: its result type.
	if t := reflect.TypeOf(ctor); t != nil && t.Kind() == reflect.Func && t.NumOut() == 1 && v != nil {
		out := t.Out(0)
		vt := reflect.TypeOf(v)
		return vt == out || out.Kind() == reflect.Interface && vt.Implements(out)
	}
	return name != "" && classOf(v) == name
}

func ctorName(ctor rt.Value) string {
	if o, ok := ctor.(*rt.Object); ok {
		if n, ok := o.Get("name").(string); ok {
			return n
		}
	}
	if n, ok := rt.GetProp(ctor, "name").(string); ok {
		return n
	}
	return ""
}

// classOf is the constructor name inspect shows for v.
func classOf(v rt.Value) string {
	s := rt.Inspect(v)
	if i := strings.IndexAny(s, " ({["); i > 0 {
		return s[:i]
	}
	return ""
}

// equals is vitest's equality: toEqual (undefined properties ignored) or
// toStrictEqual, with asymmetric matchers on either side.
func equals(a, b rt.Value, strict bool) bool {
	return rt.DeepEqualOpts(a, b, rt.DeepOpts{Strict: true, IgnoreUndefined: !strict, Custom: func(x, y rt.Value) (bool, bool) {
		if m, ok := y.(*Asym); ok {
			return m.match(x), true
		}
		if m, ok := x.(*Asym); ok {
			return m.match(y), true
		}
		return false, false
	}})
}

// AssertionError is what a failed expectation throws.
var where = os.Getenv("VITEST_WHERE") != ""

func fail(msg string) {
	if where {
		// VITEST_WHERE=1: the generated test line of the failed assertion.
		for i := 2; i < 20; i++ {
			if _, file, line, ok := runtime.Caller(i); ok && strings.HasSuffix(file, "_test.go") {
				msg += fmt.Sprintf(" (at %s:%d)", filepath.Base(file), line)
				break
			}
		}
	}
	e := rt.NewError(msg)
	e.Name = "AssertionError"
	rt.Throw(e)
}

func (a *Assertion) GetField(name string) (rt.Value, bool) {
	switch name {
	case "not":
		b := *a
		b.not = !a.not
		return &b, true
	case "resolves", "rejects":
		b := *a
		b.mode = name
		return &b, true
	}
	return nil, false
}
func (a *Assertion) SetField(string, rt.Value) bool { return false }

func (a *Assertion) HasMethod(name string) bool {
	return strings.HasPrefix(name, "to") || name == "toSatisfy"
}

func (a *Assertion) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	if !a.HasMethod(name) {
		return nil, false
	}
	if p, ok := a.actual.(*poll); ok {
		return rt.RunAsyncVoid(func() {
			var last rt.Value
			for i := 0; i < 50; i++ {
				v := rt.AwaitValue(rt.CallDynamic(p.fn))
				b := *a
				b.actual = v
				if err := tryErr(func() { b.check(name, args) }); err == nil {
					return
				} else {
					last = err
				}
				rt.Await(sleep(20))
			}
			rt.Throw(last)
		}), true
	}
	switch a.mode {
	case "resolves", "rejects":
		return rt.RunAsyncVoid(func() {
			var val, err rt.Value
			threw := false
			rt.Try(func() { val = rt.AwaitValue(a.actual) }, func(e rt.Value) { err, threw = e, true }, nil)
			b := *a
			b.mode = ""
			if a.mode == "resolves" {
				if threw {
					fail("promise rejected \"" + describeErr(err) + "\" instead of resolving")
				}
				b.actual = norm(val)
			} else {
				if !threw {
					fail("promise resolved \"" + show(val) + "\" instead of rejecting")
				}
				b.actual = err
				b.rejected = true
			}
			b.check(name, args)
		}), true
	}
	a.check(name, args)
	return rt.Undefined, true
}

func tryErr(f func()) (err rt.Value) {
	rt.Try(f, func(e rt.Value) {
		err = e
		if err == nil {
			err = rt.Undefined
		}
	}, nil)
	return
}

func describeErr(e rt.Value) string {
	if x, ok := rt.ErrorOf(e); ok {
		return x.Message
	}
	return show(e)
}

func sleep(ms float64) *rt.Promise[rt.Void] {
	p := rt.NewPromise[rt.Void]()
	rt.SetRealTimeout(func() { p.Resolve(rt.Void{}) }, ms)
	return p
}

// notAsym is expect.not: negated asymmetric matchers.
type notAsym struct{}

func (notAsym) GetField(string) (rt.Value, bool) { return nil, false }
func (notAsym) SetField(string, rt.Value) bool   { return false }
func (notAsym) HasMethod(name string) bool       { return true }
func (notAsym) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	v, _ := Expect.CallMethod(name, args...)
	if m, ok := v.(*Asym); ok {
		m.not = true
	}
	return v, true
}

// norm reads a typed nil (a Go nil pointer standing for a missing object)
// as undefined.
func norm(v rt.Value) rt.Value {
	if _, ok := v.(rt.Void); ok {
		return rt.Undefined
	}
	if _, isNull := v.(rt.NullType); !isNull && rt.IsNullish(v) {
		return rt.Undefined
	}
	return v
}
