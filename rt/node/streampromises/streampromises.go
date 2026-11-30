// Package streampromises implements node:stream/promises.
package streampromises

import (
	"scriptgo/rt"
)

// Pipeline copies every chunk of the source (any async iterable or stream)
// through optional transforms into the last stream, ends it, and resolves
// once it has finished (or rejects on the first error).
func Pipeline(streams ...rt.Value) *rt.Promise[rt.Void] {
	var opts rt.Value = rt.Undefined
	if n := len(streams); n > 0 && !rt.IsNullish(streams[n-1]) && rt.HasProp(streams[n-1], "signal") && !rt.HasMethod(streams[n-1], "write") {
		opts = streams[n-1]
		streams = streams[:n-1]
	}
	_ = opts
	return rt.RunAsync(func() rt.Void {
		if len(streams) < 2 {
			return rt.Void{}
		}
		src := streams[0]
		for _, mid := range streams[1 : len(streams)-1] {
			if rt.TypeOf(mid) == "function" {
				src = rt.CallDynamic(mid, src)
			}
		}
		dst := streams[len(streams)-1]
		if rt.TypeOf(dst) == "function" {
			rt.AwaitValue(rt.CallDynamic(dst, src))
			return rt.Void{}
		}
		var failed rt.Value
		done := rt.NewPromise[rt.Void]()
		settled := false
		settle := func() {
			if !settled {
				settled = true
				done.Resolve(rt.Void{})
			}
		}
		rt.CallMethod(dst, "once", "error", rt.Value(func(e rt.Value) {
			failed = e
			settle()
		}))
		rt.CallMethod(dst, "once", "finish", rt.Value(func() { settle() }))
		rt.CallMethod(dst, "once", "close", rt.Value(func() { settle() }))
		it := rt.AsyncIterValues(src)
		for failed == nil {
			r := rt.Await(it.Next())
			if r.Done {
				break
			}
			rt.CallMethod(dst, "write", r.Value)
		}
		if failed == nil {
			rt.CallMethod(dst, "end")
		}
		rt.Await(done)
		if failed != nil {
			rt.Throw(failed)
		}
		return rt.Void{}
	})
}
