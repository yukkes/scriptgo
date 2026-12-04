// Package vitest runs vitest test files on the node:test registry
// (scriptgo/rt/node/testrunner): describe/it/test with their modifiers,
// lifecycle hooks, expect with matchers and asymmetric matchers, and vi.
package vitest

import (
	"fmt"
	"math"
	"regexp"
	"strings"

	"scriptgo/rt"
	tr "scriptgo/rt/node/testrunner"
)

// TestAPI is it / test: callable, with .skip, .only, .todo, .fails,
// .skipIf(c), .runIf(c), .each(table) and .concurrent/.sequential.
type TestAPI struct {
	suite bool
	flags tr.Flags
}

func (a *TestAPI) register(args ...rt.Value) {
	if a.suite {
		tr.RegisterSuite(a.flags, args...)
	} else {
		tr.Register(a.flags, args...)
	}
}

func (a *TestAPI) with(f func(*tr.Flags)) TestFn {
	b := *a
	f(&b.flags)
	return b.fn()
}

// TestFn is the callable form of a TestAPI: it, test, describe and their
// modified forms (it.skip, it.skipIf(c), ...), with the modifiers as
// members.
type TestFn func(args ...rt.Value) rt.Value

type apiKey struct{}

func (a *TestAPI) fn() TestFn {
	return func(args ...rt.Value) rt.Value {
		if len(args) == 1 {
			if _, ok := args[0].(apiKey); ok {
				return a
			}
		}
		a.register(args...)
		return rt.Undefined
	}
}

func (f TestFn) api() *TestAPI                  { return f(apiKey{}).(*TestAPI) }
func (f TestFn) Call(args ...rt.Value) rt.Value { return f(args...) }
func (f TestFn) GetField(name string) (rt.Value, bool) {
	return f.api().GetField(name)
}
func (f TestFn) SetField(string, rt.Value) bool { return false }
func (f TestFn) HasMethod(name string) bool     { return f.api().HasMethod(name) }
func (f TestFn) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	return f.api().CallMethod(name, args...)
}

func (a *TestAPI) GetField(name string) (rt.Value, bool) {
	switch name {
	case "skip":
		return a.with(func(f *tr.Flags) { f.Skip = true }), true
	case "only":
		return a.with(func(f *tr.Flags) { f.Only = true }), true
	case "todo":
		return a.with(func(f *tr.Flags) { f.Todo = true }), true
	case "fails":
		return a.with(func(f *tr.Flags) { f.Fails = true }), true
	case "concurrent", "sequential", "shuffle":
		return a.fn(), true
	}
	return nil, false
}
func (a *TestAPI) SetField(string, rt.Value) bool { return false }

func (a *TestAPI) HasMethod(name string) bool {
	switch name {
	case "skipIf", "runIf", "each", "for":
		return true
	}
	_, ok := a.GetField(name)
	return ok
}

func (a *TestAPI) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	arg := rt.Value(rt.Undefined)
	if len(args) > 0 {
		arg = args[0]
	}
	switch name {
	case "skipIf":
		if rt.Truthy(arg) {
			return a.with(func(f *tr.Flags) { f.Skip = true }), true
		}
		return a.fn(), true
	case "runIf":
		if !rt.Truthy(arg) {
			return a.with(func(f *tr.Flags) { f.Skip = true }), true
		}
		return a.fn(), true
	case "each", "for":
		rows := rt.IterValues(arg)
		spread := name == "each"
		// it.each spreads a row into the test's arguments only when every
		// row is an array; the title reads an array row's values either way.
		allArrays := true
		for _, row := range rows {
			allArrays = allArrays && rt.IsArray(row)
		}
		return func(args ...rt.Value) rt.Value {
			if len(args) < 2 {
				return rt.Undefined
			}
			title, fn := rt.ToString(args[0]), args[1]
			for i, row := range rows {
				row := row
				items := []rt.Value{row}
				if spread && rt.IsArray(row) {
					items = rt.IterValues(row)
				}
				callArgs := []rt.Value{row}
				if spread && allArrays {
					callArgs = items
				}
				rest := append([]rt.Value{formatTitle(title, row, items, i), func(ctx ...rt.Value) rt.Value {
					cargs := callArgs
					if !spread {
						cargs = append(append([]rt.Value(nil), callArgs...), ctx...)
					}
					return rt.CallDynamic(fn, cargs...)
				}}, args[2:]...)
				a.register(rest...)
			}
			return rt.Undefined
		}, true
	}
	if v, ok := a.GetField(name); ok {
		v.(TestFn)(args...)
		return rt.Undefined, true
	}
	return nil, false
}

var placeholder = regexp.MustCompile(`%[sdifjoO#%]|\$[A-Za-z_][\w.]*`)

// formatTitle fills each/for titles: printf-style %s %d %i %f %j %o %#,
// and $name / $a.b for object rows.
func formatTitle(title string, row rt.Value, args []rt.Value, index int) string {
	next := 0
	return placeholder.ReplaceAllStringFunc(title, func(p string) string {
		if p == "%%" {
			return "%"
		}
		if p == "%#" {
			return fmt.Sprint(index)
		}
		if strings.HasPrefix(p, "$") {
			if p == "$index" {
				return fmt.Sprint(index)
			}
			var v rt.Value = row
			for _, k := range strings.Split(p[1:], ".") {
				if rt.IsNullish(v) {
					break
				}
				v = rt.GetProp(v, k)
			}
			if s, ok := v.(string); ok {
				// $name shows a string quoted and truncated at 40 chars, as vitest's objDisplay does.
				q := "'" + strings.ReplaceAll(s, "'", "\\'") + "'"
				if rs := []rune(q); len(rs) > 40 {
					return string(rs[:38]) + "…'"
				}
				return q
			}
			if f, ok := v.(float64); ok && f == 0 {
				if math.Signbit(f) {
					return "-0"
				}
				return "+0"
			}
			return show(v)
		}
		if next >= len(args) {
			// A row with fewer values ([] spreads to none): vitest shows
			// undefined.
			return "undefined"
		}
		v := args[next]
		next++
		switch p {
		case "%s":
			if s, ok := v.(string); ok {
				return s
			}
			return show(v)
		case "%d", "%i":
			n := rt.ToNumber(v)
			if p == "%i" {
				n = float64(int64(n))
			}
			return rt.NumberToString(n)
		case "%f":
			return rt.NumberToString(rt.ToNumber(v))
		case "%j":
			return rt.ToString(rt.JSONStringify(v))
		}
		return show(v)
	})
}

func show(v rt.Value) string {
	if s, ok := v.(string); ok {
		return s
	}
	if rt.IsArray(v) {
		n := int(rt.ToNumber(rt.GetProp(v, "length")))
		if n > 3 {
			parts := make([]string, 0, 4)
			for i := 0; i < 3; i++ {
				elem := rt.GetIndex(v, float64(i))
				if s, ok := elem.(string); ok {
					parts = append(parts, "'"+strings.ReplaceAll(s, "'", "\\'")+"'")
				} else {
					parts = append(parts, rt.Inspect(elem))
				}
			}
			parts = append(parts, fmt.Sprintf("…(%d)", n-3))
			return "[ " + strings.Join(parts, ", ") + " ]"
		}
	}
	return rt.Inspect(v)
}

var (
	Describe = (&TestAPI{suite: true}).fn()
	Suite    = Describe
	It       = (&TestAPI{}).fn()
	Test     = It
)

func BeforeEach(fn rt.Value, _ ...rt.Value) { tr.BeforeEach(fn) }
func AfterEach(fn rt.Value, _ ...rt.Value)  { tr.AfterEach(fn) }
func BeforeAll(fn rt.Value, _ ...rt.Value)  { tr.Before(fn) }
func AfterAll(fn rt.Value, _ ...rt.Value)   { tr.After(fn) }

// OnTestFinished registers a cleanup for the running test.
func OnTestFinished(fn rt.Value, _ ...rt.Value) { onFinished = append(onFinished, fn) }

var onFinished []rt.Value

func init() {
	tr.OnTestEnd = append(tr.OnTestEnd, func() {
		fs := onFinished
		onFinished = nil
		for i := len(fs) - 1; i >= 0; i-- {
			rt.AwaitValue(rt.CallDynamic(fs[i]))
		}
		Vi.endTest()
	})
}

// Go methods for the direct calls the compiler emits (it.skip(...),
// describe.skipIf(c)(...), it.each(rows)(...)).
func (f TestFn) Skip(args ...rt.Value) rt.Value       { return f.member("skip")(args...) }
func (f TestFn) Only(args ...rt.Value) rt.Value       { return f.member("only")(args...) }
func (f TestFn) Todo(args ...rt.Value) rt.Value       { return f.member("todo")(args...) }
func (f TestFn) Fails(args ...rt.Value) rt.Value      { return f.member("fails")(args...) }
func (f TestFn) Concurrent(args ...rt.Value) rt.Value { return f(args...) }
func (f TestFn) Sequential(args ...rt.Value) rt.Value { return f(args...) }
func (f TestFn) SkipIf(c rt.Value) TestFn {
	v, _ := f.api().CallMethod("skipIf", c)
	return v.(TestFn)
}
func (f TestFn) RunIf(c rt.Value) TestFn {
	v, _ := f.api().CallMethod("runIf", c)
	return v.(TestFn)
}
func (f TestFn) Each(table rt.Value, _ ...rt.Value) func(...rt.Value) rt.Value {
	v, _ := f.api().CallMethod("each", table)
	return v.(func(...rt.Value) rt.Value)
}
func (f TestFn) For(table rt.Value, _ ...rt.Value) func(...rt.Value) rt.Value {
	v, _ := f.api().CallMethod("for", table)
	return v.(func(...rt.Value) rt.Value)
}

func (f TestFn) member(name string) TestFn {
	v, _ := f.api().GetField(name)
	return v.(TestFn)
}
