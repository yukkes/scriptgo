package rt

import (
	"sync"
	"sync/atomic"
	"unsafe"
	"weak"
)

var haveFuncOrigins atomic.Bool

// A callable object (a test spy, vi.fn()) converted to a Go func type, to sit
// in a typed field or parameter, is still that object in JavaScript:
// FuncOrigin gives it back from the Go func, for spy assertions and ===.

type funcOrigin struct {
	fn     weak.Pointer[uintptr] // the Go func's closure, to tell a reused address
	origin Value
}

var funcOrigins struct {
	sync.Mutex
	m map[uintptr]funcOrigin
}

// noteFuncOrigin records that the Go func fn stands for origin.
func noteFuncOrigin(fn any, origin Value) {
	p := funcIdentity(fn)
	if p == 0 {
		return
	}
	funcOrigins.Lock()
	defer funcOrigins.Unlock()
	if funcOrigins.m == nil {
		funcOrigins.m = map[uintptr]funcOrigin{}
	}
	// Drop entries whose funcs are gone, now and then.
	if len(funcOrigins.m) > 1024 && len(funcOrigins.m)&1023 == 0 {
		for k, e := range funcOrigins.m {
			if e.fn.Value() == nil {
				delete(funcOrigins.m, k)
			}
		}
	}
	haveFuncOrigins.Store(true)
	funcOrigins.m[p] = funcOrigin{weak.Make((*uintptr)(unsafe.Pointer(p))), origin}
}

// FuncOrigin is the callable object the Go func v was converted from, or v.
func FuncOrigin(v Value) Value {
	if !haveFuncOrigins.Load() || !isFuncValue(v) {
		return v
	}
	p := funcIdentity(v)
	funcOrigins.Lock()
	e, ok := funcOrigins.m[p]
	funcOrigins.Unlock()
	if ok && uintptr(unsafe.Pointer(e.fn.Value())) == p {
		return e.origin
	}
	return v
}
