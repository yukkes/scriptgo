package vitest

import (
	"os"

	"scriptgo/rt"
	nodeprocess "scriptgo/rt/node/process"
)

type result struct {
	kind  string // "return" or "throw"
	value rt.Value
}

// Mock is a vi.fn() / vi.spyOn() function.
type Mock struct {
	impl     rt.Value
	once     []rt.Value
	original rt.Value
	restore  func()
	calls    [][]rt.Value
	results  []result
	order    []float64
	name     string
}

var (
	allMocks  []*Mock
	callOrder float64
)

func newMock(impl rt.Value) *Mock {
	m := &Mock{impl: impl, original: impl, name: "vi.fn()"}
	allMocks = append(allMocks, m)
	return m
}

func mockOf(v rt.Value) *Mock {
	if m, ok := rt.FuncOrigin(v).(*Mock); ok {
		return m
	}
	fail(show(v) + " is not a spy or a call to a spy!")
	return nil
}

func (m *Mock) Call(args ...rt.Value) rt.Value {
	m.calls = append(m.calls, append([]rt.Value(nil), args...))
	callOrder++
	m.order = append(m.order, callOrder)
	impl := m.impl
	if len(m.once) > 0 {
		impl, m.once = m.once[0], m.once[1:]
	}
	var res rt.Value = rt.Undefined
	if !rt.IsNullish(impl) {
		var err rt.Value
		threw := false
		rt.Try(func() { res = rt.CallDynamic(impl, args...) }, func(e rt.Value) { err, threw = e, true }, nil)
		if threw {
			m.results = append(m.results, result{"throw", err})
			rt.Throw(err)
		}
	}
	m.results = append(m.results, result{"return", res})
	return res
}

func (m *Mock) state() *rt.Object {
	calls := rt.NewArray[rt.Value]()
	for _, c := range m.calls {
		calls.Push(rt.NewArray(c...))
	}
	results := rt.NewArray[rt.Value]()
	for _, r := range m.results {
		results.Push(rt.NewObject("type", r.kind, "value", r.value))
	}
	var last rt.Value = rt.Undefined
	if len(m.calls) > 0 {
		last = rt.NewArray(m.calls[len(m.calls)-1]...)
	}
	order := rt.NewArray[rt.Value]()
	for _, o := range m.order {
		order.Push(o)
	}
	return rt.NewObject("calls", calls, "results", results, "lastCall", last,
		"invocationCallOrder", order, "instances", rt.NewArray[rt.Value](), "contexts", rt.NewArray[rt.Value]())
}

func (m *Mock) GetField(name string) (rt.Value, bool) {
	switch name {
	case "mock":
		return m.state(), true
	case "name":
		return "spy", true
	case "length":
		return 0.0, true
	}
	return nil, false
}
func (m *Mock) SetField(string, rt.Value) bool { return false }

func (m *Mock) HasMethod(name string) bool {
	switch name {
	case "mockImplementation", "mockImplementationOnce", "mockReturnValue", "mockReturnValueOnce",
		"mockResolvedValue", "mockResolvedValueOnce", "mockRejectedValue", "mockRejectedValueOnce",
		"mockClear", "mockReset", "mockRestore", "getMockName", "mockName", "mockReturnThis",
		"withImplementation", "getMockImplementation", "call", "apply", "bind":
		return true
	}
	return false
}

func constant(v rt.Value) rt.Value { return func(...rt.Value) rt.Value { return v } }

func resolved(v rt.Value) rt.Value {
	return func(...rt.Value) rt.Value { return rt.PromiseResolve[rt.Value](v) }
}

func rejected(v rt.Value) rt.Value {
	return func(...rt.Value) rt.Value { return rt.PromiseReject[rt.Value](v) }
}

func (m *Mock) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	arg := rt.Value(rt.Undefined)
	if len(args) > 0 {
		arg = args[0]
	}
	switch name {
	case "mockImplementation":
		m.impl = arg
	case "mockImplementationOnce":
		m.once = append(m.once, arg)
	case "mockReturnValue":
		m.impl = constant(arg)
	case "mockReturnValueOnce":
		m.once = append(m.once, constant(arg))
	case "mockResolvedValue":
		m.impl = resolved(arg)
	case "mockResolvedValueOnce":
		m.once = append(m.once, resolved(arg))
	case "mockRejectedValue":
		m.impl = rejected(arg)
	case "mockRejectedValueOnce":
		m.once = append(m.once, rejected(arg))
	case "mockReturnThis":
	case "mockClear":
		m.calls, m.results, m.order = nil, nil, nil
	case "mockReset":
		m.calls, m.results, m.order, m.once = nil, nil, nil, nil
		m.impl = m.original
	case "mockRestore":
		m.calls, m.results, m.order, m.once = nil, nil, nil, nil
		m.impl = m.original
		if m.restore != nil {
			m.restore()
			m.restore = nil
		}
	case "getMockName":
		return m.name, true
	case "mockName":
		m.name = rt.ToString(arg)
	case "getMockImplementation":
		return m.impl, true
	case "withImplementation":
		saved := m.impl
		m.impl = arg
		var cb rt.Value = rt.Undefined
		if len(args) > 1 {
			cb = args[1]
		}
		r := rt.CallDynamic(cb)
		if p, ok := r.(interface{ Then(...rt.Value) rt.Value }); ok {
			_ = p
		}
		m.impl = saved
		return r, true
	case "call":
		if len(args) > 0 {
			return m.Call(args[1:]...), true
		}
		return m.Call(), true
	case "apply":
		if len(args) > 1 {
			return m.Call(rt.IterValues(args[1])...), true
		}
		return m.Call(), true
	case "bind":
		return m, true
	default:
		return nil, false
	}
	return m, true
}

// ViObject is vi.
type ViObject struct {
	globals map[string]stub
	envs    map[string]stub
}

type stub struct {
	had bool
	old rt.Value
}

// Vi is the vi export.
var Vi = &ViObject{}

func (v *ViObject) endTest() {
	// Pi's vitest configs set unstubEnvs.
	v.unstubEnvs()
}

func (v *ViObject) unstubEnvs() {
	for k, s := range v.envs {
		if s.had {
			nodeprocess.Env.Set(k, rt.Some(rt.ToString(s.old)))
			os.Setenv(k, rt.ToString(s.old))
		} else {
			nodeprocess.Env.Delete(k)
			os.Unsetenv(k)
		}
	}
	v.envs = nil
}

func (v *ViObject) GetField(string) (rt.Value, bool) { return nil, false }
func (v *ViObject) SetField(string, rt.Value) bool   { return false }
func (v *ViObject) HasMethod(name string) bool {
	switch name {
	case "fn", "spyOn", "mocked", "hoisted", "stubGlobal", "unstubAllGlobals", "stubEnv", "unstubAllEnvs",
		"restoreAllMocks", "clearAllMocks", "resetAllMocks", "waitFor", "waitUntil", "mock", "doMock", "unmock",
		"importActual", "importMock", "isMockFunction", "useFakeTimers", "useRealTimers", "isFakeTimers",
		"advanceTimersByTime", "advanceTimersByTimeAsync", "advanceTimersToNextTimer", "advanceTimersToNextTimerAsync",
		"runAllTimers", "runAllTimersAsync", "runOnlyPendingTimers", "runOnlyPendingTimersAsync", "setSystemTime",
		"getTimerCount", "clearAllTimers", "getRealSystemTime", "runAllTicks", "resetModules", "dynamicImportSettled":
		return true
	}
	return false
}

func (v *ViObject) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	arg := func(i int) rt.Value {
		if i < len(args) {
			return args[i]
		}
		return rt.Undefined
	}
	switch name {
	case "fn":
		return newMock(arg(0)), true
	case "spyOn":
		obj, key := arg(0), rt.ToString(arg(1))
		if access := arg(2); access == "get" || access == "set" {
			return spyOnAccessor(obj, key, access.(string)), true
		}
		orig := rt.GetProp(obj, key)
		if m, ok := orig.(*Mock); ok {
			return m, true
		}
		m := newMock(orig)
		if !rt.SetPropOK(obj, key, m) {
			fail("vi.spyOn: cannot replace " + key + " on " + show(obj))
		}
		m.restore = func() { rt.SetProp(obj, key, orig) }
		return m, true
	case "mocked":
		return arg(0), true
	case "hoisted":
		return rt.CallDynamic(arg(0)), true
	case "isMockFunction":
		_, ok := rt.FuncOrigin(arg(0)).(*Mock)
		return ok, true
	case "stubGlobal":
		k := rt.ToString(arg(0))
		if v.globals == nil {
			v.globals = map[string]stub{}
		}
		if _, ok := v.globals[k]; !ok {
			v.globals[k] = stub{rt.HasProp(rt.GlobalThis, k), rt.GetProp(rt.GlobalThis, k)}
		}
		rt.SetProp(rt.GlobalThis, k, arg(1))
		return v, true
	case "unstubAllGlobals":
		for k, s := range v.globals {
			rt.SetProp(rt.GlobalThis, k, s.old)
		}
		v.globals = nil
		return v, true
	case "stubEnv":
		k := rt.ToString(arg(0))
		if v.envs == nil {
			v.envs = map[string]stub{}
		}
		if _, ok := v.envs[k]; !ok {
			had := nodeprocess.Env.Has(k)
			var old rt.Value = rt.Undefined
			if had {
				old = nodeprocess.Env.Get(k).V
			}
			v.envs[k] = stub{had, old}
		}
		if rt.IsUndefined(arg(1)) {
			nodeprocess.Env.Delete(k)
			os.Unsetenv(k)
		} else {
			s := rt.ToString(arg(1))
			nodeprocess.Env.Set(k, rt.Some(s))
			os.Setenv(k, s)
		}
		return v, true
	case "unstubAllEnvs":
		v.unstubEnvs()
		return v, true
	case "restoreAllMocks":
		for _, m := range allMocks {
			if m.restore != nil {
				m.CallMethod("mockRestore")
			}
		}
		return v, true
	case "clearAllMocks":
		for _, m := range allMocks {
			m.CallMethod("mockClear")
		}
		return v, true
	case "resetAllMocks":
		for _, m := range allMocks {
			m.CallMethod("mockReset")
		}
		return v, true
	case "waitFor", "waitUntil":
		fn := arg(0)
		timeout, interval := 1000.0, 50.0
		if n, ok := arg(1).(float64); ok {
			timeout = n
		} else if !rt.IsNullish(arg(1)) {
			if n, ok := rt.GetProp(arg(1), "timeout").(float64); ok {
				timeout = n
			}
			if n, ok := rt.GetProp(arg(1), "interval").(float64); ok {
				interval = n
			}
		}
		until := name == "waitUntil"
		return rt.RunAsync(func() rt.Value {
			var last rt.Value
			for waited := 0.0; ; waited += interval {
				var res rt.Value
				err := tryErr(func() { res = rt.AwaitValue(rt.CallDynamic(fn)) })
				if err == nil && (!until || rt.Truthy(res)) {
					return res
				}
				last = err
				if waited >= timeout {
					if last == nil {
						last = rt.NewError("Timed out in waitUntil!")
					}
					rt.Throw(last)
				}
				rt.Await(sleep(interval))
			}
		}), true
	case "mock", "doMock", "unmock", "resetModules":
		// Module mocking replaces imports at load time, which a compiled
		// program cannot do; files using it are left out of the build.
		return rt.Undefined, true
	case "dynamicImportSettled":
		return rt.PromiseResolve[rt.Value](rt.Undefined), true
	case "runAllTicks":
		return v, true
	case "useFakeTimers":
		rt.FakeTimersInstall()
		return v, true
	case "useRealTimers":
		rt.FakeTimersUninstall()
		return v, true
	case "isFakeTimers":
		return rt.FakeTimersActive(), true
	case "setSystemTime":
		t := arg(0)
		if d, ok := t.(*rt.Date); ok {
			t = d.GetTime()
		} else if _, ok := t.(string); ok {
			t = rt.NewDate(t).GetTime()
		}
		rt.FakeSetSystemTime(rt.ToNumber(t))
		return v, true
	case "getRealSystemTime":
		return rt.RealNow(), true
	case "getTimerCount":
		return rt.FakeTimerCount(), true
	case "clearAllTimers":
		rt.FakeClearAll()
		return v, true
	case "advanceTimersByTime":
		rt.FakeAdvance(rt.ToNumber(arg(0)), false)
		return v, true
	case "advanceTimersToNextTimer":
		rt.FakeNextTimer(false)
		return v, true
	case "runAllTimers":
		rt.FakeRunAll(false)
		return v, true
	case "runOnlyPendingTimers":
		rt.FakeRunPending(false)
		return v, true
	case "advanceTimersByTimeAsync", "advanceTimersToNextTimerAsync", "runAllTimersAsync", "runOnlyPendingTimersAsync":
		ms := rt.ToNumber(arg(0))
		return rt.RunAsync(func() rt.Value {
			switch name {
			case "advanceTimersByTimeAsync":
				rt.FakeAdvance(ms, true)
			case "advanceTimersToNextTimerAsync":
				rt.FakeNextTimer(true)
			case "runAllTimersAsync":
				rt.FakeRunAll(true)
			default:
				rt.FakeRunPending(true)
			}
			return v
		}), true
	}
	fail("vi." + name + " is not supported")
	return nil, false
}

// spyOnAccessor is vi.spyOn(obj, key, "get" | "set"): the getter or setter
// becomes a mock that runs the original until given another implementation.
func spyOnAccessor(obj rt.Value, key, access string) *Mock {
	o, ok := obj.(*rt.Object)
	if !ok {
		fail("vi.spyOn: cannot spy on the " + access + "ter of " + key + " on " + show(obj))
	}
	slot, had := o.Slot(key)
	if had {
		// The spy changes a copy; the original stays intact to restore.
		o.SetSlot(key, rt.CloneSlot(slot), true)
	}
	var m *Mock
	if access == "get" {
		m = newMock(func(...rt.Value) rt.Value { return rt.SlotValue(slot) })
		o.DefineAccessor(key, func() rt.Value { return m.Call() }, nil)
	} else {
		m = newMock(func(...rt.Value) rt.Value { return rt.Undefined })
		if !rt.IsAccessorSlot(slot) {
			// A data property keeps reading as its value.
			cur := rt.SlotValue(slot)
			o.DefineAccessor(key, func() rt.Value { return cur }, nil)
		}
		o.DefineAccessor(key, nil, func(v rt.Value) { m.Call(v) })
	}
	m.restore = func() { o.SetSlot(key, slot, had) }
	return m
}
