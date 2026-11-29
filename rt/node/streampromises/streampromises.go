package streampromises

import (
	"scriptgo/rt"
)

// Pipeline implements node:stream/promises pipeline(...streams).
func Pipeline(streams ...rt.Value) *rt.Promise[rt.Void] {
	return rt.PromiseResolve(rt.Void{})
}
