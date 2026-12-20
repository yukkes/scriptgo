package core

import "io"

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
func ThrowError(e *JSError) *Thrown { return &Thrown{Value: ErrorValue(e)} }
func ThrowValue(v Val) *Thrown      { return &Thrown{Value: v, Dynamic: true} }

// Flow snapshots a function's return or throw across a try/finally region.
// Its zero value means normal fallthrough. Finally overrides only when it
// returns, throws or jumps itself; ordinary fallthrough preserves the
// earlier flow. A Jump identifies a statically resolved enclosing loop or
// switch target across the region boundary.
type Flow[T any] struct {
	Value    T
	Thrown   *Thrown
	Jump     uint32
	Returned bool
}

// WriteUncaught writes an uncaught value on the entry error path. Stack
// frames and the Node launcher decoration are outside this formatter.
func WriteUncaught(out io.Writer, thrown *Thrown) error {
	return writeUncaughtLine(out, thrown, "")
}

// WriteProgramException adds the pinned ScriptC launcher prefix without
// importing Go's panic/stack machinery into the generated entry path.
func WriteProgramException(out io.Writer, thrown *Thrown) error {
	return writeUncaughtLine(out, thrown, "Uncaught ")
}

func writeUncaughtLine(out io.Writer, thrown *Thrown, prefix string) error {
	text := ""
	if thrown.Value.Tag == ErrorTag {
		value := thrown.Value.NarrowError()
		text = value.Name().UTF8()
		if value.Message() != "" {
			text += ": " + value.Message().UTF8()
		}
	} else if prefix != "" && thrown.Value.Tag == NumberTag {
		// ScriptC's executable epilogue uses Number's string conversion:
		// e.g. both signs of zero print "0", not inspected "-0".
		text = FormatNumber(thrown.Value.Num)
	} else {
		text = InspectScalar(thrown.Value).UTF8()
	}
	_, err := io.WriteString(out, prefix+text+"\n")
	return err
}
