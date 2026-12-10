package rt

import (
	"sync"
	"sync/atomic"
	"unsafe"
	"weak"
)

var haveFuncOrigins atomic.Bool
var funcOriginBits [16]atomic.Uint64 // 1024-bit Bloom filter over funcIdentity(fn)

func funcOriginBit(p uintptr) (uint, uint64) {
	h := (p >> 4) ^ (p >> 14)
	return uint((h >> 6) & 15), uint64(1) << uint(h&63)
}

func hasFuncOrigin(v Value) bool {
	if !haveFuncOrigins.Load() {
		return false
	}
	p := funcIdentity(v)
	if p == 0 {
		return false
	}
	w, bit := funcOriginBit(p)
	if funcOriginBits[w].Load()&bit == 0 {
		return false
	}
	funcOrigins.Lock()
	e, ok := funcOrigins.m[p]
	funcOrigins.Unlock()
	return ok && uintptr(unsafe.Pointer(e.fn.Value())) == p
}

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
	w, bit := funcOriginBit(p)
	funcOriginBits[w].Or(bit)
	haveFuncOrigins.Store(true)
	funcOrigins.m[p] = funcOrigin{weak.Make((*uintptr)(unsafe.Pointer(p))), origin}
}

// FuncOrigin is the callable object the Go func v was converted from, or v.
func FuncOrigin(v Value) Value {
	if !haveFuncOrigins.Load() || !isFuncValue(v) {
		return v
	}
	p := funcIdentity(v)
	if p == 0 {
		return v
	}
	w, bit := funcOriginBit(p)
	if funcOriginBits[w].Load()&bit == 0 {
		return v
	}
	funcOrigins.Lock()
	e, ok := funcOrigins.m[p]
	funcOrigins.Unlock()
	if ok && uintptr(unsafe.Pointer(e.fn.Value())) == p {
		return e.origin
	}
	return v
}

// NoteNarrowed records that w, an adapter calling full with fewer
// parameters than full declares, stands for full: JavaScript passes a caller's
// extra arguments on to full, which a later widening adapter does through
// NarrowedOrigin.
func NoteNarrowed[F any](w F, full Value) F {
	a := any(w)
	// The record holds a weak pointer to w's closure, which must be on the
	// heap: storing it makes w escape.
	narrowSink.Store(&a)
	noteFuncOrigin(a, full)
	return w
}

var narrowSink atomic.Pointer[any]

// NarrowedOrigin is the function the Go func fn was narrowed from
// (NoteNarrowed or a converted callable object), if any.
func NarrowedOrigin(fn Value) (Value, bool) {
	if !haveFuncOrigins.Load() {
		return nil, false
	}
	p := funcIdentity(fn)
	if p == 0 {
		return nil, false
	}
	w, bit := funcOriginBit(p)
	if funcOriginBits[w].Load()&bit == 0 {
		return nil, false
	}
	funcOrigins.Lock()
	e, ok := funcOrigins.m[p]
	funcOrigins.Unlock()
	if ok && uintptr(unsafe.Pointer(e.fn.Value())) == p {
		return e.origin, true
	}
	return nil, false
}

// AdaptCache is one adapter site's 8-slot cache of recent adapters and the
// functions they adapt.
type AdaptCache struct {
	slots [8]atomic.Pointer[adaptEntry]
	next  atomic.Uint32
}

type adaptEntry struct {
	id uintptr
	fn any // keeps the adapted function, so id is not reused while cached
	f  any
}

// Adapt is mk(fn), reusing a cached adapter at this site when fn is the same
// function: a function adapted to another Go func type stays one function
// value across conversions.
func Adapt[F, G any](c *AdaptCache, fn F, mk func(F) G) G {
	id := funcIdentity(any(fn))
	if id == 0 {
		return mk(fn)
	}
	for i := range c.slots {
		e := c.slots[i].Load()
		if e == nil {
			break
		}
		if e.id == id {
			// A site in a generic function serves each instantiation: the
			// cached adapter counts only when it has this one's type.
			if g, ok := e.f.(G); ok {
				return g
			}
		}
	}
	g := mk(fn)
	idx := (c.next.Add(1) - 1) & 7
	c.slots[idx].Store(&adaptEntry{id, fn, g})
	return g
}
