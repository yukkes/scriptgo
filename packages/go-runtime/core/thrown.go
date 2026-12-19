package core

// Thrown is the payload of a JavaScript throw, not a Go panic. The Go
// backend returns it along its explicit throwing ABI. A non-nil payload
// always represents a throw independently of the JavaScript value it holds.
type Thrown struct {
	Value   Val
	Dynamic bool
}

func ThrowNumber(n float64) *Thrown { return &Thrown{Value: Number(n)} }
func ThrowBoolean(b bool) *Thrown   { return &Thrown{Value: Boolean(b)} }
func ThrowText(s Text) *Thrown      { return &Thrown{Value: TextValue(s)} }
func ThrowValue(v Val) *Thrown      { return &Thrown{Value: v, Dynamic: true} }

// Flow snapshots a function's return or throw across a try/finally region.
// Its zero value means normal fallthrough. Finally overrides only when it
// returns or throws itself; ordinary fallthrough preserves the earlier flow.
type Flow[T any] struct {
	Value    T
	Thrown   *Thrown
	Returned bool
}
