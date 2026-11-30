// Package stream implements core Node.js node:stream helpers (Readable, Writable,
// PassThrough, Readable.from, async iteration over chunks).
package stream

import (
	"io"

	"scriptgo/rt"
	"scriptgo/rt/node/events"
)

// Readable and Writable alias PassThrough so child_process stdio streams and
// PassThrough share the exact same methods (On, Once, Off, RemoveListener,
// Write, End, Destroy, SetEncoding, Pipe, Chunks).
type Readable = PassThrough
type Writable = PassThrough

// PassThrough is a bidirectional stream backed by EventEmitter.
type PassThrough struct {
	*events.EventEmitter
	chunks   []rt.Value
	ended    bool
	sink     io.WriteCloser
	Encoding string
}

func NewPassThrough() *PassThrough {
	return &PassThrough{EventEmitter: events.NewEventEmitter()}
}

// NewWritableSink wraps an io.WriteCloser (such as a child process stdin pipe).
func NewWritableSink(w io.WriteCloser) *PassThrough {
	return &PassThrough{EventEmitter: events.NewEventEmitter(), sink: w}
}

func (p *PassThrough) SetEncoding(enc string) *PassThrough {
	p.Encoding = enc
	return p
}

func (p *PassThrough) Destroy(_ ...rt.Value) *PassThrough {
	if p.sink != nil {
		_ = p.sink.Close()
		p.sink = nil
	}
	p.ended = true
	p.Emit("close")
	return p
}

func (p *PassThrough) Write(chunk rt.Value, _ ...rt.Value) bool {
	if p.sink != nil {
		switch x := chunk.(type) {
		case string:
			_, _ = p.sink.Write([]byte(x))
		case *rt.Bytes:
			_, _ = p.sink.Write(x.Data)
		default:
			_, _ = p.sink.Write([]byte(rt.ToString(chunk)))
		}
		return true
	}
	p.chunks = append(p.chunks, chunk)
	p.Emit("data", chunk)
	return true
}

func (p *PassThrough) End(chunk ...rt.Value) {
	if len(chunk) > 0 && !rt.IsUndefined(chunk[0]) {
		p.Write(chunk[0])
	}
	if p.sink != nil {
		_ = p.sink.Close()
		p.sink = nil
	}
	p.ended = true
	p.Emit("end")
	p.Emit("finish")
}

// Chunks returns all written chunks as an AsyncGenerator for `for await`.
func (p *PassThrough) Chunks() *rt.AsyncGenerator[rt.Value] {
	return rt.NewAsyncGenerator(func(yield func(rt.Value)) {
		for _, c := range p.chunks {
			yield(c)
		}
	})
}

// AsyncIterator supports `for await (const chunk of readable)`.
func (p *PassThrough) AsyncIterator() *rt.AsyncGenerator[rt.Value] {
	return p.Chunks()
}

// ReadableFrom wraps an Array into an AsyncGenerator.
func ReadableFrom[T any](items *rt.Array[T]) *rt.AsyncGenerator[T] {
	return rt.NewAsyncGenerator(func(yield func(T)) {
		for _, it := range items.Items {
			yield(it)
		}
	})
}
