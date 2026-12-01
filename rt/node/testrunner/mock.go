package testrunner

import "scriptgo/rt"

// MockTracker is node:test's mock (and a test context's t.mock).
type MockTracker struct {
	restores []func()
}

func newMockTracker() *MockTracker { return &MockTracker{} }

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

// RestoreAll restores every method mock.method replaced.
func (m *MockTracker) RestoreAll() {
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
func (m *MockTracker) GetField(string) (rt.Value, bool) { return nil, false }
func (m *MockTracker) SetField(string, rt.Value) bool   { return false }
