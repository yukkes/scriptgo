package timerspromises

import (
	"scriptgo/rt"
)

// SetTimeout implements node:timers/promises setTimeout(delay, value, options).
func SetTimeout(args ...rt.Value) *rt.Promise[rt.Value] {
	var ms float64
	if len(args) > 0 {
		ms = rt.ToNumber(args[0])
	}
	var val rt.Value = rt.Undefined
	if len(args) > 1 {
		val = args[1]
	}
	var sig *rt.AbortSignal
	if len(args) > 2 && !rt.IsNullish(args[2]) {
		if s, ok := rt.GetProp(args[2], "signal").(*rt.AbortSignal); ok {
			sig = s
		}
	}
	return rt.NewPromiseExecutor[rt.Value](func(resolve func(...rt.Value), reject func(...rt.Value)) {
		if sig != nil && sig.Aborted {
			reject(sig.Reason)
			return
		}
		var timer float64
		done := false
		if sig != nil {
			sig.AddEventListener("abort", func() {
				if done {
					return
				}
				done = true
				rt.ClearTimeout(timer)
				reject(sig.Reason)
			})
		}
		timer = rt.SetTimeout(func() {
			if done {
				return
			}
			done = true
			resolve(val)
		}, ms)
	})
}
