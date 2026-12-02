package testrunner

import "scriptgo/rt"

// MockTracker is node:test's mock (and a test context's t.mock).
type MockTracker struct {
	restores []func()
	// Timers is mock.timers.
	Timers *MockTimers
}

func newMockTracker() *MockTracker { return &MockTracker{Timers: &MockTimers{}} }

// MockTimers is mock.timers: setTimeout, setInterval and Date on a clock
// the test advances (rt/faketimers.go).
type MockTimers struct{ enabled bool }

// Enable is mock.timers.enable({apis?, now?}).
func (m *MockTimers) Enable(options ...rt.Value) {
	var apis []string
	now := 0.0
	if len(options) > 0 && !rt.IsNullish(options[0]) {
		if a := rt.GetProp(options[0], "apis"); !rt.IsNullish(a) {
			for _, v := range rt.IterValues(a) {
				apis = append(apis, rt.ToString(v))
			}
		}
		if n := rt.GetProp(options[0], "now"); !rt.IsNullish(n) {
			now = rt.ToNumber(n)
		}
	}
	rt.FakeTimersInstallAPIs(apis, now)
	m.enabled = true
}

// Tick is mock.timers.tick(ms = 1).
func (m *MockTimers) Tick(ms ...float64) {
	d := 1.0
	if len(ms) > 0 {
		d = ms[0]
	}
	rt.FakeAdvance(d, false)
}

// RunAll is mock.timers.runAll().
func (m *MockTimers) RunAll() { rt.FakeRunAll(false) }

// SetTime is mock.timers.setTime(ms).
func (m *MockTimers) SetTime(ms float64) { rt.FakeSetSystemTime(ms) }

// Reset is mock.timers.reset(): the real timers again.
func (m *MockTimers) Reset() {
	if m.enabled {
		rt.FakeTimersUninstall()
		m.enabled = false
	}
}

func (m *MockTimers) GetField(string) (rt.Value, bool) { return nil, false }
func (m *MockTimers) SetField(string, rt.Value) bool   { return false }
func (m *MockTimers) HasMethod(name string) bool {
	switch name {
	case "enable", "tick", "runAll", "setTime", "reset":
		return true
	}
	return false
}
func (m *MockTimers) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	switch name {
	case "enable":
		m.Enable(args...)
	case "tick":
		if len(args) > 0 {
			m.Tick(rt.ToNumber(args[0]))
		} else {
			m.Tick()
		}
	case "runAll":
		m.RunAll()
	case "setTime":
		if len(args) > 0 {
			m.SetTime(rt.ToNumber(args[0]))
		}
	case "reset":
		m.Reset()
	default:
		return nil, false
	}
	return rt.Undefined, true
}

// Mock is the module's mock export.
var Mock = newMockTracker()

// MockFunction is a function made by mock.fn or mock.method: calling it
// records the call and runs its implementation.
type MockFunction struct {
	impl, original rt.Value
	once           map[int]rt.Value
	calls          *rt.Array[rt.Value]
	ctx            *mockContext
}

type mockContext struct{ f *MockFunction }

func newMockFunction(original, impl rt.Value) *MockFunction {
	f := &MockFunction{impl: impl, original: original, once: map[int]rt.Value{}, calls: rt.NewArray[rt.Value]()}
	f.ctx = &mockContext{f}
	return f
}

func (f *MockFunction) Call(args ...rt.Value) rt.Value {
	impl := f.impl
	if o, ok := f.once[len(f.calls.Items)]; ok {
		impl = o
	}
	call := rt.NewObject("arguments", rt.NewArray(args...), "this", rt.Undefined)
	var result rt.Value = rt.Undefined
	var thrown rt.Value
	threw := false
	rt.Try(func() {
		if !rt.IsNullish(impl) {
			result = rt.CallDynamic(impl, args...)
		}
	}, func(e rt.Value) { thrown, threw = e, true }, nil)
	if threw {
		call.Put("error", thrown)
		call.Put("result", rt.Undefined)
	} else {
		call.Put("result", result)
	}
	f.calls.Push(call)
	if threw {
		rt.Throw(thrown)
	}
	return result
}

func (f *MockFunction) GetField(name string) (rt.Value, bool) {
	switch name {
	case "mock":
		return f.ctx, true
	case "name":
		return "mock", true
	}
	return nil, false
}
func (f *MockFunction) SetField(string, rt.Value) bool { return false }

func (c *mockContext) GetField(name string) (rt.Value, bool) {
	if name == "calls" {
		return c.f.calls, true
	}
	return nil, false
}
func (c *mockContext) SetField(string, rt.Value) bool { return false }
func (c *mockContext) HasMethod(name string) bool {
	switch name {
	case "callCount", "mockImplementation", "mockImplementationOnce", "resetCalls", "restore":
		return true
	}
	return false
}
func (c *mockContext) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	arg := func(i int) rt.Value {
		if i < len(args) {
			return args[i]
		}
		return rt.Undefined
	}
	switch name {
	case "callCount":
		return c.f.calls.Length(), true
	case "mockImplementation":
		c.f.impl = arg(0)
		return rt.Undefined, true
	case "mockImplementationOnce":
		at := len(c.f.calls.Items)
		if n, ok := arg(1).(float64); ok {
			at = int(n)
		}
		c.f.once[at] = arg(0)
		return rt.Undefined, true
	case "resetCalls":
		c.f.calls = rt.NewArray[rt.Value]()
		return rt.Undefined, true
	case "restore":
		c.f.impl = c.f.original
		return rt.Undefined, true
	}
	return nil, false
}

// Fn is mock.fn(original?, implementation?).
func (m *MockTracker) Fn(args ...rt.Value) *MockFunction {
	var original, impl rt.Value = rt.Undefined, rt.Undefined
	if len(args) > 0 && rt.TypeOf(args[0]) == "function" {
		original, impl = args[0], args[0]
	}
	if len(args) > 1 && rt.TypeOf(args[1]) == "function" {
		impl = args[1]
	}
	return newMockFunction(original, impl)
}

// Method is mock.method(object, name, implementation?).
func (m *MockTracker) Method(obj rt.Value, name string, args ...rt.Value) *MockFunction {
	original := rt.GetProp(obj, name)
	impl := original
	if len(args) > 0 && rt.TypeOf(args[0]) == "function" {
		impl = args[0]
	}
	f := newMockFunction(original, impl)
	rt.SetProp(obj, name, f)
	m.restores = append(m.restores, func() { rt.SetProp(obj, name, original) })
	return f
}

// RestoreAll restores every method mock.method replaced (and the real
// timers: the test's mock is reset when it ends).
func (m *MockTracker) RestoreAll() {
	m.Timers.Reset()
	for i := len(m.restores) - 1; i >= 0; i-- {
		m.restores[i]()
	}
	m.restores = nil
}

func (m *MockTracker) Reset() { m.RestoreAll() }

func (m *MockTracker) HasMethod(name string) bool {
	switch name {
	case "fn", "method", "restoreAll", "reset":
		return true
	}
	return false
}
func (m *MockTracker) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	switch name {
	case "fn":
		return m.Fn(args...), true
	case "method":
		if len(args) >= 2 {
			return m.Method(args[0], rt.ToString(args[1]), args[2:]...), true
		}
	case "restoreAll", "reset":
		m.RestoreAll()
		return rt.Undefined, true
	}
	return nil, false
}
func (m *MockTracker) GetField(name string) (rt.Value, bool) {
	if name == "timers" {
		return m.Timers, true
	}
	return nil, false
}
func (m *MockTracker) SetField(string, rt.Value) bool   { return false }
