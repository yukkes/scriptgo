package rt

import (
	"sync"
	"unsafe"
	"weak"
)

// Repeated s += t on a JS string is linear in V8, whose strings are ropes;
// on Go strings each step copies s, so a loop that builds a long string is
// quadratic. strAppend makes it amortized linear without changing the
// string representation: when a ends exactly where a buffer it lives in has
// been written up to, b is written into the buffer's spare capacity and the
// result shares the bytes of a. Strings already handed out only cover bytes
// up to their own end, which never change, so sharing is safe.
//
// A one-off concatenation allocates exactly (no spare capacity); only a
// result that is extended again gets a buffer with room to grow, doubled
// each time it fills.

// Concatenations shorter than this take the plain a + b path.
const growMinLen = 256

type growBuf struct {
	base weak.Pointer[byte] // the buffer's first byte; nil once collected
	len  int                // bytes written: strings end at most here
	cap  int
}

var growBufs struct {
	sync.Mutex
	slots [8]growBuf
	next  int
}

// StrAdd is a + b where a may be a string being built up (s += "x"): short
// results take Go's +, longer ones strAppend.
func StrAdd(a, b string) string {
	if len(a)+len(b) < growMinLen {
		return a + b
	}
	return strAppend(a, b)
}

func strAppend(a, b string) string {
	la, lb := len(a), len(b)
	if la+lb < growMinLen || lb == 0 || la == 0 {
		return a + b
	}
	end := uintptr(unsafe.Pointer(unsafe.StringData(a))) + uintptr(la)
	g := &growBufs
	g.Lock()
	for i := range g.slots {
		s := &g.slots[i]
		p := s.base.Value()
		if p == nil {
			continue
		}
		start := uintptr(unsafe.Pointer(p))
		if start+uintptr(s.len) != end || end-uintptr(la) < start {
			continue
		}
		if s.len+lb <= s.cap {
			// Room left: write b after a, in place.
			dst := unsafe.Slice(p, s.cap)
			copy(dst[s.len:], b)
			s.len += lb
			g.Unlock()
			return unsafe.String(unsafe.StringData(a), la+lb)
		}
		// Full: move a into a buffer twice the size.
		buf := make([]byte, la+lb, 2*(la+lb))
		copy(buf, a)
		copy(buf[la:], b)
		*s = growBuf{base: weak.Make(unsafe.SliceData(buf)), len: la + lb, cap: cap(buf)}
		g.Unlock()
		return unsafe.String(unsafe.SliceData(buf), la+lb)
	}
	buf := make([]byte, la+lb)
	copy(buf, a)
	copy(buf[la:], b)
	g.slots[g.next] = growBuf{base: weak.Make(unsafe.SliceData(buf)), len: la + lb, cap: la + lb}
	g.next = (g.next + 1) % len(g.slots)
	g.Unlock()
	return unsafe.String(unsafe.SliceData(buf), la+lb)
}
