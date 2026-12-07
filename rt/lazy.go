package rt

import "unsafe"

// Lazy is the local function in *p, which mk(i) makes and stores there at
// its first use. F is a func type.
//
// A block's local functions are closures over its variables: made all at
// block entry, a call that uses few of them pays for every one.
func Lazy[F any](p *F, mk func(int), i int) F {
	if *(*unsafe.Pointer)(unsafe.Pointer(p)) == nil {
		mk(i)
	}
	return *p
}
