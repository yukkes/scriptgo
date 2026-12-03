// Package vm implements minimal Node.js node:vm helpers.
package vm

import (
	"runtime"
	"strings"

	"scriptgo/rt"
)

// RunInNewContext implements vm.runInNewContext(code, contextObject?, options?).
// Supports Node's standard `v8.setFlagsFromString("--expose-gc"); vm.runInNewContext("gc")`
// idiom; arbitrary dynamic JS evaluation is outside static compilation scope.
func RunInNewContext(code string, _ ...rt.Value) rt.Value {
	if strings.TrimSpace(code) == "gc" {
		return func(_ ...rt.Value) rt.Value {
			runtime.GC()
			return rt.Undefined
		}
	}
	rt.Throw(rt.NewError("vm.runInNewContext: dynamic code evaluation is not supported: " + code))
	return rt.Undefined
}
