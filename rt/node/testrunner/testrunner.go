// Package testrunner is node:test: describe/it/test register tests while a
// test file's top-level code runs, and Run executes them on the event loop
// in order, as `node --test` does for one file.
package testrunner

import (
	"fmt"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"

	"scriptgo/rt"
	nodeprocess "scriptgo/rt/node/process"
)

type suite struct {
	name                  string
	parent                *suite
	skip, todo, only      bool
	children              []any // *suite or *test
	before, after         []rt.Value
	beforeEach, afterEach []rt.Value
}

type test struct {
	name             string
	fn               rt.Value
	skip, todo, only bool
	fails            bool
}

// Result is the outcome of one test.
type Result struct {
	Name    string // suite names and the test name, joined by " > "
	Err     rt.Value
	Skipped bool
	Todo    bool
}

var (
	root    = &suite{}
	current = root
	anyOnly bool
)

// Exclude names tests ("suite > test") not to run, with the reason: they
// count as skipped.
var Exclude = map[string]string{}

// Reset forgets all registered tests (between test files).
func Reset() {
	root = &suite{}
	current = root
	anyOnly = false
	rt.FakeTimersUninstall()
	// As in vitest, process.exit in a test throws instead of ending the run.
	rt.ExitHook = func(code int) {
		rt.Throw(rt.NewError(fmt.Sprintf("process.exit unexpectedly called with \"%d\"", code)))
	}
}

type flags struct{ skip, todo, only, fails bool }

// Flags mark a registered test or suite (vitest's modifiers).
type Flags struct{ Skip, Todo, Only, Fails bool }

func (f Flags) internal() flags { return flags{f.Skip, f.Todo, f.Only, f.Fails} }

// Register registers a test (name?, options?, fn?) with flags.
func Register(f Flags, args ...rt.Value) { addTest(f.internal(), args) }

// RegisterSuite registers a suite (name?, options?, fn?) with flags.
func RegisterSuite(f Flags, args ...rt.Value) { describe(f.internal(), args) }

// parse reads (name?, options?, fn?) as node:test does.
func parse(args []rt.Value, f flags) (string, rt.Value, flags) {
	name := ""
	var fn rt.Value
	for _, a := range args {
		switch x := a.(type) {
		case string:
			name = x
		default:
			if rt.TypeOf(a) == "function" {
				fn = a
				if name == "" {
					name = rt.ToString(rt.GetProp(a, "name"))
				}
			} else if !rt.IsNullish(a) {
				if v := rt.GetProp(a, "skip"); rt.Truthy(v) {
					f.skip = true
				}
				if v := rt.GetProp(a, "todo"); rt.Truthy(v) {
					f.todo = true
				}
				if v := rt.GetProp(a, "only"); rt.Truthy(v) {
					f.only = true
				}
			}
		}
	}
	return name, fn, f
}

func describe(f flags, args []rt.Value) {
	name, fn, f := parse(args, f)
	s := &suite{name: name, parent: current, skip: f.skip, todo: f.todo, only: f.only}
	if f.only {
		anyOnly = true
	}
	current.children = append(current.children, s)
	if fn != nil {
		prev := current
		current = s
		defer func() { current = prev }()
		rt.AwaitValue(rt.CallDynamic(fn, rt.NewObject()))
	}
}

func addTest(f flags, args []rt.Value) {
	name, fn, f := parse(args, f)
	if f.only {
		anyOnly = true
	}
	if fn == nil && !f.skip {
		f.todo = true
	}
	current.children = append(current.children, &test{name: name, fn: fn, skip: f.skip, todo: f.todo, only: f.only, fails: f.fails})
}

// SuiteFn is describe / suite: callable, with .skip, .todo and .only.
type SuiteFn func(args ...rt.Value)

func (SuiteFn) Skip(args ...rt.Value) { describe(flags{skip: true}, args) }
func (SuiteFn) Todo(args ...rt.Value) { describe(flags{todo: true}, args) }
func (SuiteFn) Only(args ...rt.Value) { describe(flags{only: true}, args) }

// TestFn is it / test: callable, with .skip, .todo and .only.
type TestFn func(args ...rt.Value)

func (TestFn) Skip(args ...rt.Value) { addTest(flags{skip: true}, args) }
func (TestFn) Todo(args ...rt.Value) { addTest(flags{todo: true}, args) }
func (TestFn) Only(args ...rt.Value) { addTest(flags{only: true}, args) }

var (
	Describe SuiteFn = func(args ...rt.Value) { describe(flags{}, args) }
	Suite            = Describe
	It       TestFn  = func(args ...rt.Value) { addTest(flags{}, args) }
	Test             = It
)

// Default is the default export: test.
func Default(args ...rt.Value) { addTest(flags{}, args) }

func Before(fn rt.Value, _ ...rt.Value)     { current.before = append(current.before, fn) }
func After(fn rt.Value, _ ...rt.Value)      { current.after = append(current.after, fn) }
func BeforeEach(fn rt.Value, _ ...rt.Value) { current.beforeEach = append(current.beforeEach, fn) }
func AfterEach(fn rt.Value, _ ...rt.Value)  { current.afterEach = append(current.afterEach, fn) }

// call runs a test function or hook, awaiting what it returns, and returns
// what it throws.
func call(fn rt.Value, args ...rt.Value) rt.Value {
	_, err := callResult(fn, args...)
	return err
}

// OnTestEnd runs after every test (vitest restores its stubs there).
var OnTestEnd []func()

func callResult(fn rt.Value, args ...rt.Value) (res rt.Value, err rt.Value) {
	defer func() {
		// A Go runtime error (a nil dereference in converted code) fails
		// the test rather than the run.
		if r := recover(); r != nil {
			if th, ok := r.(*rt.Thrown); ok {
				err = th.Value
				return
			}
			err = rt.NewError(fmt.Sprintf("Go panic: %v\n%s", r, debug.Stack()))
		}
	}()
	rt.Try(func() {
		res = awaitWithTimeout(rt.CallDynamic(fn, args...))
	}, func(e rt.Value) {
		err = e
		if err == nil {
			err = rt.Undefined
		}
	}, nil)
	return res, err
}

// Run runs the registered tests in order and returns their results. It
// runs on the event loop (inside rt.RunAsync).
func Run() []Result {
	var out []Result
	runSuite(root, nil, false, &out)
	return out
}

func hasOnly(s *suite) bool {
	if s.only {
		return true
	}
	for _, c := range s.children {
		switch x := c.(type) {
		case *suite:
			if hasOnly(x) {
				return true
			}
		case *test:
			if x.only {
				return true
			}
		}
	}
	return false
}

func runSuite(s *suite, path []string, skipped bool, out *[]Result) {
	if s.name != "" {
		path = append(append([]string(nil), path...), s.name)
	}
	skipped = skipped || s.skip || s.todo
	if !skipped {
		for _, h := range s.before {
			res, err := callResult(h)
			if err != nil {
				*out = append(*out, Result{Name: strings.Join(append(path, "before"), " > "), Err: err})
				skipped = true
			} else if rt.TypeOf(res) == "function" {
				s.after = append([]rt.Value{res}, s.after...)
			}
		}
	}
	for _, c := range s.children {
		switch x := c.(type) {
		case *suite:
			if anyOnly && !hasOnly(x) && !s.only {
				continue
			}
			runSuite(x, path, skipped, out)
		case *test:
			if anyOnly && !x.only && !s.only {
				continue
			}
			name := strings.Join(append(path, x.name), " > ")
			if _, ex := Exclude[name]; ex || skipped || x.skip || x.todo || x.fn == nil {
				*out = append(*out, Result{Name: name, Skipped: true, Todo: x.todo})
				continue
			}
			*out = append(*out, runTest(s, x, name))
		}
	}
	if !skipped {
		for _, h := range s.after {
			if err := call(h); err != nil {
				*out = append(*out, Result{Name: strings.Join(append(path, "after"), " > "), Err: err})
			}
		}
	}
}

func eachHooks(s *suite, after bool) []rt.Value {
	var chain []*suite
	for x := s; x != nil; x = x.parent {
		chain = append(chain, x)
	}
	var hooks []rt.Value
	if after {
		for _, x := range chain {
			hooks = append(hooks, x.afterEach...)
		}
	} else {
		for i := len(chain) - 1; i >= 0; i-- {
			hooks = append(hooks, chain[i].beforeEach...)
		}
	}
	return hooks
}

// unhandled collects rejections nobody handled while a test ran: they fail
// it, as vitest and node --test report them.
var unhandled []rt.Value

func init() {
	rt.OnUnhandledRejection = func(reason rt.Value) { unhandled = append(unhandled, reason) }
	rt.OnUncaughtException = func(err rt.Value) { unhandled = append(unhandled, err) }
	// Tests run their JavaScript fixtures with spawn(process.execPath, ...):
	// that is node, as under vitest. The test binary would run every test
	// again in each child (and so on).
	if node, err := exec.LookPath("node"); err == nil {
		nodeprocess.ExecPath = node
	} else {
		nodeprocess.ExecPath = "node"
	}
}

func runTest(s *suite, t *test, name string) Result {
	ctx := newContext(t.name)
	unhandled = nil
	var err rt.Value
	for _, h := range eachHooks(s, false) {
		var res rt.Value
		if res, err = callResult(h, ctx); err != nil {
			break
		}
		if rt.TypeOf(res) == "function" {
			// vitest: a beforeEach may return its cleanup.
			ctx.after = append([]rt.Value{res}, ctx.after...)
		}
	}
	if err == nil {
		err = call(t.fn, ctx)
		if t.fails {
			if err == nil {
				err = rt.NewError("Expect test to fail")
			} else {
				err = nil
			}
		}
	}
	for _, h := range ctx.after {
		if e := call(h); e != nil && err == nil {
			err = e
		}
	}
	for _, h := range eachHooks(s, true) {
		if e := call(h, ctx); e != nil && err == nil {
			err = e
		}
	}
	ctx.Mock.RestoreAll()
	for _, f := range OnTestEnd {
		f()
	}
	if ctx.skipped {
		return Result{Name: name, Skipped: true}
	}
	if err == nil && len(unhandled) > 0 && !t.fails {
		err = unhandled[0]
	}
	unhandled = nil
	return Result{Name: name, Err: err}
}

// Context is the TestContext a test function receives.
type Context struct {
	Name    string
	Mock    *MockTracker
	after   []rt.Value
	skipped bool
}

func newContext(name string) *Context { return &Context{Name: name, Mock: newMockTracker()} }

func (c *Context) GetField(name string) (rt.Value, bool) {
	switch name {
	case "name":
		return c.Name, true
	case "mock":
		return c.Mock, true
	}
	return nil, false
}
func (c *Context) SetField(string, rt.Value) bool { return false }
func (c *Context) HasMethod(name string) bool {
	switch name {
	case "skip", "todo", "diagnostic", "after", "plan", "test":
		return true
	}
	return false
}
func (c *Context) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	switch name {
	case "skip", "todo":
		c.skipped = true
		return rt.Undefined, true
	case "diagnostic", "plan":
		return rt.Undefined, true
	case "after":
		if len(args) > 0 {
			c.after = append(c.after, args[0])
		}
		return rt.Undefined, true
	case "test":
		// A subtest runs now, as part of this test.
		_, fn, f := parse(args, flags{})
		return rt.RunAsyncVoid(func() {
			if fn == nil || f.skip || f.todo {
				return
			}
			if err := call(fn, newContext("")); err != nil {
				rt.Throw(err)
			}
		}), true
	}
	return nil, false
}

// Timeout is how long a test or hook may take (ms), as vitest's testTimeout.
var Timeout = 10000.0

func init() {
	if v := os.Getenv("UPSTREAM_TIMEOUT"); v != "" {
		fmt.Sscan(v, &Timeout)
	}
}

// awaitWithTimeout awaits v; a promise still pending after Timeout fails
// with vitest's timeout error (the test's own work is left behind).
func awaitWithTimeout(v rt.Value) rt.Value {
	if !isPromise(v) {
		return v
	}
	timeout := rt.NewPromise[rt.Value]()
	id := rt.SetRealTimeout(func() {
		timeout.Reject(rt.NewError(fmt.Sprintf("Test timed out in %vms.", Timeout)))
	}, Timeout)
	defer rt.ClearTimeout(id)
	return rt.AwaitValue(rt.PromiseRaceDyn(rt.NewArray[rt.Value](v, timeout)))
}

func isPromise(v rt.Value) bool {
	return strings.HasPrefix(fmt.Sprintf("%T", v), "*rt.Promise[")
}

// After is t.after(fn): fn runs once the test is done.
func (c *Context) After(fn rt.Value, _ ...rt.Value) { c.after = append(c.after, fn) }

// Skip is t.skip(message?).
func (c *Context) Skip(_ ...rt.Value) { c.skipped = true }

// Todo is t.todo(message?).
func (c *Context) Todo(_ ...rt.Value) { c.skipped = true }

// Diagnostic is t.diagnostic(message): not reported.
func (c *Context) Diagnostic(_ ...rt.Value) {}
