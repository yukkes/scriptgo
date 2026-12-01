// Package streampromises implements node:stream/promises.
package streampromises

import (
	"scriptgo/rt"
	nodestream "scriptgo/rt/node/stream"
)

// chunks delivers the data of a pipeline source to emit, waiting for it on
// the event loop: async generators (fetch bodies, Readable.fromWeb), event
// streams (fs.createReadStream, child output) and other async iterables.
func chunks(src rt.Value, emit func(rt.Value)) {
	drain := func(next func() (rt.Value, bool)) {
		for {
			v, ok := next()
			if !ok {
				return
			}
			emit(v)
		}
	}
	switch s := src.(type) {
	case *rt.AsyncGenerator[*rt.Bytes]:
		drain(func() (rt.Value, bool) { r := rt.Await(s.Next()); return r.Value, !r.Done })
	case *rt.AsyncGenerator[string]:
		drain(func() (rt.Value, bool) { r := rt.Await(s.Next()); return r.Value, !r.Done })
	case *rt.AsyncGenerator[rt.Value]:
		drain(func() (rt.Value, bool) { r := rt.Await(s.Next()); return r.Value, !r.Done })
	case *nodestream.PassThrough:
		done := rt.NewPromise[rt.Void]()
		s.On("data", func(args ...rt.Value) rt.Value {
			if len(args) > 0 {
				emit(args[0])
			}
			return rt.Undefined
		})
		s.Once("end", func(...rt.Value) rt.Value { done.Resolve(rt.Void{}); return rt.Undefined })
		s.Once("error", func(args ...rt.Value) rt.Value {
			var reason rt.Value = rt.Undefined
			if len(args) > 0 {
				reason = args[0]
			}
			done.Reject(reason)
			return rt.Undefined
		})
		rt.Await(done)
	default:
		g := rt.AsyncIterValues(src)
		drain(func() (rt.Value, bool) { r := rt.Await(g.Next()); return r.Value, !r.Done })
	}
}

// Pipeline is pipeline(source, ...transforms, destination): it copies the
// source into the destination and resolves when the destination finished.
func Pipeline(streams ...rt.Value) *rt.Promise[rt.Void] {
	return rt.RunAsyncVoid(func() {
		if len(streams) < 2 {
			rt.Throw(rt.NewTypeError("pipeline requires a source and a destination"))
		}
		src, dst := streams[0], streams[len(streams)-1]
		write := func(chunk rt.Value) {
			if w, ok := dst.(*nodestream.PassThrough); ok {
				w.Write(chunk)
				return
			}
			rt.CallMethod(dst, "write", chunk)
		}
		chunks(src, write)
		if w, ok := dst.(*nodestream.PassThrough); ok {
			w.End()
			return
		}
		rt.CallMethod(dst, "end")
	})
}
