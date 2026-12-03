package util

import "scriptgo/rt"

func init() {
	rt.RegisterBuiltinModule("util", func() rt.Value {
		return rt.NewObject(
			"format", Format, "inspect", Inspect, "stripVTControlCharacters", StripVTControlCharacters,
			"promisify", Promisify, "TextDecoder", NewTextDecoder,
		)
	})
}

// Promisify is util.promisify(fn): fn called with a trailing (err, value)
// callback, as a function returning a promise. A function with its own
// promisified form (util.promisify.custom) gives that.
func Promisify(fn rt.Value) rt.Value {
	if c, ok := fn.(interface{ Promisified() rt.Value }); ok {
		return c.Promisified()
	}
	return func(args ...rt.Value) rt.Value {
		p := rt.NewPromise[rt.Value]()
		done := func(res ...rt.Value) rt.Value {
			switch {
			case len(res) > 0 && !rt.IsNullish(res[0]):
				p.Reject(res[0])
			case len(res) > 1:
				p.Resolve(res[1])
			default:
				p.Resolve(rt.Undefined)
			}
			return rt.Undefined
		}
		rt.CallDynamic(fn, append(append([]rt.Value(nil), args...), done)...)
		return p
	}
}

// Module is the module object (import * as m / a default import used as a
// value).
func Module() rt.Value { m, _ := rt.BuiltinModule("util"); return m }
