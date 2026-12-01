package vitest

import "scriptgo/rt"

// typeChecker is expectTypeOf(x): type assertions are checked by the
// TypeScript compiler, so at run time every member and call is a no-op.
type typeChecker struct{}

func ExpectTypeOf(...rt.Value) rt.Value { return typeChecker{} }

func (typeChecker) GetField(string) (rt.Value, bool) { return typeChecker{}, true }
func (typeChecker) SetField(string, rt.Value) bool   { return false }
func (typeChecker) HasMethod(string) bool            { return true }
func (typeChecker) CallMethod(string, ...rt.Value) (rt.Value, bool) {
	return typeChecker{}, true
}
