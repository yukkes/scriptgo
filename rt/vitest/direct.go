// Code generated for direct Go calls (vi.fn() compiles to Vi.Fn()). DO NOT EDIT.

package vitest

import "scriptgo/rt"

func (v *ViObject) Fn(args ...rt.Value) rt.Value    { r, _ := v.CallMethod("fn", args...); return r }
func (v *ViObject) SpyOn(args ...rt.Value) rt.Value { r, _ := v.CallMethod("spyOn", args...); return r }
func (v *ViObject) Mocked(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("mocked", args...)
	return r
}
func (v *ViObject) Hoisted(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("hoisted", args...)
	return r
}
func (v *ViObject) IsMockFunction(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("isMockFunction", args...)
	return r
}
func (v *ViObject) StubGlobal(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("stubGlobal", args...)
	return r
}
func (v *ViObject) UnstubAllGlobals(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("unstubAllGlobals", args...)
	return r
}
func (v *ViObject) StubEnv(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("stubEnv", args...)
	return r
}
func (v *ViObject) UnstubAllEnvs(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("unstubAllEnvs", args...)
	return r
}
func (v *ViObject) RestoreAllMocks(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("restoreAllMocks", args...)
	return r
}
func (v *ViObject) ClearAllMocks(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("clearAllMocks", args...)
	return r
}
func (v *ViObject) ResetAllMocks(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("resetAllMocks", args...)
	return r
}
func (v *ViObject) WaitFor(args ...rt.Value) *rt.Promise[rt.Value] {
	r, _ := v.CallMethod("waitFor", args...)
	return r.(*rt.Promise[rt.Value])
}
func (v *ViObject) WaitUntil(args ...rt.Value) *rt.Promise[rt.Value] {
	r, _ := v.CallMethod("waitUntil", args...)
	return r.(*rt.Promise[rt.Value])
}
func (v *ViObject) Mock(args ...rt.Value) rt.Value { r, _ := v.CallMethod("mock", args...); return r }
func (v *ViObject) DoMock(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("doMock", args...)
	return r
}
func (v *ViObject) Unmock(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("unmock", args...)
	return r
}
func (v *ViObject) ResetModules(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("resetModules", args...)
	return r
}
func (v *ViObject) DynamicImportSettled(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("dynamicImportSettled", args...)
	return r
}
func (v *ViObject) RunAllTicks(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("runAllTicks", args...)
	return r
}
func (v *ViObject) UseFakeTimers(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("useFakeTimers", args...)
	return r
}
func (v *ViObject) UseRealTimers(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("useRealTimers", args...)
	return r
}
func (v *ViObject) IsFakeTimers(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("isFakeTimers", args...)
	return r
}
func (v *ViObject) AdvanceTimersByTime(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("advanceTimersByTime", args...)
	return r
}
func (v *ViObject) AdvanceTimersByTimeAsync(args ...rt.Value) *rt.Promise[rt.Value] {
	r, _ := v.CallMethod("advanceTimersByTimeAsync", args...)
	return r.(*rt.Promise[rt.Value])
}
func (v *ViObject) AdvanceTimersToNextTimer(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("advanceTimersToNextTimer", args...)
	return r
}
func (v *ViObject) AdvanceTimersToNextTimerAsync(args ...rt.Value) *rt.Promise[rt.Value] {
	r, _ := v.CallMethod("advanceTimersToNextTimerAsync", args...)
	return r.(*rt.Promise[rt.Value])
}
func (v *ViObject) RunAllTimers(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("runAllTimers", args...)
	return r
}
func (v *ViObject) RunAllTimersAsync(args ...rt.Value) *rt.Promise[rt.Value] {
	r, _ := v.CallMethod("runAllTimersAsync", args...)
	return r.(*rt.Promise[rt.Value])
}
func (v *ViObject) RunOnlyPendingTimers(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("runOnlyPendingTimers", args...)
	return r
}
func (v *ViObject) RunOnlyPendingTimersAsync(args ...rt.Value) *rt.Promise[rt.Value] {
	r, _ := v.CallMethod("runOnlyPendingTimersAsync", args...)
	return r.(*rt.Promise[rt.Value])
}
func (v *ViObject) SetSystemTime(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("setSystemTime", args...)
	return r
}
func (v *ViObject) GetTimerCount(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("getTimerCount", args...)
	return r
}
func (v *ViObject) ClearAllTimers(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("clearAllTimers", args...)
	return r
}
func (v *ViObject) GetRealSystemTime(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("getRealSystemTime", args...)
	return r
}
func (v *ViObject) ImportActual(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("importActual", args...)
	return r
}
func (v *ViObject) ImportMock(args ...rt.Value) rt.Value {
	r, _ := v.CallMethod("importMock", args...)
	return r
}
func (e ExpectFn) ObjectContaining(args ...rt.Value) rt.Value {
	r, _ := e.CallMethod("objectContaining", args...)
	return r
}
func (e ExpectFn) ArrayContaining(args ...rt.Value) rt.Value {
	r, _ := e.CallMethod("arrayContaining", args...)
	return r
}
func (e ExpectFn) StringContaining(args ...rt.Value) rt.Value {
	r, _ := e.CallMethod("stringContaining", args...)
	return r
}
func (e ExpectFn) StringMatching(args ...rt.Value) rt.Value {
	r, _ := e.CallMethod("stringMatching", args...)
	return r
}
func (e ExpectFn) Any(args ...rt.Value) rt.Value { r, _ := e.CallMethod("any", args...); return r }
func (e ExpectFn) Anything(args ...rt.Value) rt.Value {
	r, _ := e.CallMethod("anything", args...)
	return r
}
func (e ExpectFn) Soft(args ...rt.Value) rt.Value { r, _ := e.CallMethod("soft", args...); return r }
func (e ExpectFn) Poll(args ...rt.Value) rt.Value { r, _ := e.CallMethod("poll", args...); return r }
func (e ExpectFn) Assertions(args ...rt.Value) rt.Value {
	r, _ := e.CallMethod("assertions", args...)
	return r
}
func (e ExpectFn) HasAssertions(args ...rt.Value) rt.Value {
	r, _ := e.CallMethod("hasAssertions", args...)
	return r
}
func (e ExpectFn) CloseTo(args ...rt.Value) rt.Value {
	r, _ := e.CallMethod("closeTo", args...)
	return r
}
func (e ExpectFn) Unreachable(args ...rt.Value) rt.Value {
	r, _ := e.CallMethod("unreachable", args...)
	return r
}
