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
	sink      io.WriteCloser
	Encoding  string
	Writable  bool
	readEnded bool
	iterating int
	waiters   []func()
	Destroyed bool
}

func NewPassThrough() *PassThrough {
	return &PassThrough{EventEmitter: events.NewEventEmitter(), Writable: true}
}

// NewWritableSink wraps an io.WriteCloser (such as a child process stdin pipe).
func NewWritableSink(w io.WriteCloser) *PassThrough {
	return &PassThrough{EventEmitter: events.NewEventEmitter(), sink: w, Writable: true}
}

func (p *PassThrough) On(event string, fn rt.Value) *PassThrough {
	p.EventEmitter.On(event, fn)
	return p
}

func (p *PassThrough) Once(event string, fn rt.Value) *PassThrough {
	p.EventEmitter.Once(event, fn)
	return p
}

func (p *PassThrough) Off(event string, fn rt.Value) *PassThrough {
	p.EventEmitter.Off(event, fn)
	return p
}

func (p *PassThrough) RemoveListener(event string, fn rt.Value) *PassThrough {
	p.EventEmitter.RemoveListener(event, fn)
	return p
}

func (p *PassThrough) RemoveAllListeners(event ...string) *PassThrough {
	p.EventEmitter.RemoveAllListeners(event...)
	return p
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
	p.Writable = false
	p.Destroyed = true
	p.wake()
	p.Emit("close")
	return p
}

func (p *PassThrough) Write(chunk rt.Value, args ...rt.Value) bool {
	for _, a := range args {
		if rt.TypeOf(a) == "function" {
			defer rt.QueueMicrotask(func() { rt.CallDynamic(a, rt.Null) })
		}
	}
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
	if p.iterating > 0 || p.ListenerCount("data") == 0 {
		p.chunks = append(p.chunks, chunk)
		p.wake()
	}
	p.Emit("data", chunk)
	return true
}

func (p *PassThrough) End(chunk ...rt.Value) *PassThrough {
	if len(chunk) > 0 && !rt.IsUndefined(chunk[0]) {
		p.Write(chunk[0])
	}
	if p.sink != nil {
		_ = p.sink.Close()
		p.sink = nil
	}
	p.ended = true
	p.Writable = false
	p.wake()
	p.Emit("finish")
	if !p.readEnded {
		p.readEnded = true
		p.Emit("end")
	}
	return p
}

// Push delivers a chunk read from the underlying source (readable side):
// it is emitted as "data" (decoded when an encoding is set) and buffered for
// async iteration.
func (p *PassThrough) Push(data []byte) {
	var chunk rt.Value = rt.BytesFromSlice(data, true)
	if p.Encoding != "" {
		chunk = rt.BytesFromSlice(data, true).ToString(p.Encoding)
	}
	if p.iterating > 0 || p.ListenerCount("data") == 0 {
		p.chunks = append(p.chunks, chunk)
		p.wake()
	}
	p.Emit("data", chunk)
}

// EndReadable signals the end of the readable side ("end", then "close").
func (p *PassThrough) EndReadable() {
	if p.readEnded {
		return
	}
	p.readEnded = true
	p.ended = true
	p.wake()
	p.Emit("end")
	p.Emit("close")
}

func (p *PassThrough) wake() {
	ws := p.waiters
	p.waiters = nil
	for _, w := range ws {
		w()
	}
}

// Chunks yields chunks as they arrive until the stream ends.
func (p *PassThrough) Chunks() *rt.AsyncGenerator[rt.Value] {
	return rt.NewAsyncGenerator(func(yield func(rt.Value)) {
		p.iterating++
		defer func() { p.iterating-- }()
		for {
			for len(p.chunks) > 0 {
				c := p.chunks[0]
				p.chunks = p.chunks[1:]
				yield(c)
			}
			if p.ended {
				return
			}
			wait := rt.NewPromise[rt.Void]()
			p.waiters = append(p.waiters, func() { wait.Resolve(rt.Void{}) })
			rt.Await(wait)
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

// Readable_From is Readable.from(iterable).
func Readable_From(src rt.Value, _ ...rt.Value) *rt.AsyncGenerator[rt.Value] {
	return rt.AsyncIterValues(src)
}

// Readable_FromWeb is Readable.fromWeb(webStream): an async iterable of its chunks.
func Readable_FromWeb(src rt.Value, _ ...rt.Value) *rt.AsyncGenerator[rt.Value] {
	return rt.AsyncIterValues(src)
}
