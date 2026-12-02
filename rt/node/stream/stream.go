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
	// Readable/Writable report whether the stream can still be read from or
	// written to (stream.readable / stream.writable).
	Readable  bool
	Writable  bool
	Destroyed bool
	// OnListen, when set, is told each event a listener is added for: a
	// view of another stream subscribes to it on demand.
	OnListen func(event string)
	// OnDestroy, when set, is told the stream was destroyed.
	OnDestroy func()
}

// The EventEmitter methods return the stream itself so calls chain.
func (p *PassThrough) On(event string, fn rt.Value) *PassThrough {
	p.EventEmitter.On(event, fn)
	if p.OnListen != nil {
		p.OnListen(event)
	}
	return p
}
func (p *PassThrough) AddListener(event string, fn rt.Value) *PassThrough {
	p.EventEmitter.AddListener(event, fn)
	if p.OnListen != nil {
		p.OnListen(event)
	}
	return p
}
func (p *PassThrough) Once(event string, fn rt.Value) *PassThrough {
	p.EventEmitter.Once(event, fn)
	if p.OnListen != nil {
		p.OnListen(event)
	}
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

func NewPassThrough() *PassThrough {
	return &PassThrough{EventEmitter: events.NewEventEmitter(), Readable: true, Writable: true}
}

// NewWritableSink wraps an io.WriteCloser (such as a child process stdin pipe).
func NewWritableSink(w io.WriteCloser) *PassThrough {
	return &PassThrough{EventEmitter: events.NewEventEmitter(), sink: w, Writable: true}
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
	p.Destroyed, p.Readable, p.Writable = true, false, false
	p.Emit("close")
	if p.OnDestroy != nil {
		p.OnDestroy()
	}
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
	p.Emit("end")
	p.Emit("finish")
	// autoDestroy (the default) closes the stream once it has finished.
	if !p.Destroyed {
		p.Destroyed, p.Readable = true, false
		p.Emit("close")
	}
	return p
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

// ReadableFromWeb is Readable.fromWeb(webStream): the web stream (an async
// iterable of chunks) is read as a Node stream.
func ReadableFromWeb(web rt.Value, _ ...rt.Value) rt.Value { return web }

// ReadableFrom is Readable.from(iterable).
func ReadableFromIterable(iterable rt.Value, _ ...rt.Value) rt.Value {
	return rt.AsyncIterValues(iterable)
}

// ---- dynamic access (rt.Fields, rt.Methods) ---------------------------------

// GetField reads stream state properties.
func (p *PassThrough) GetField(name string) (rt.Value, bool) {
	switch name {
	case "readable":
		return p.Readable, true
	case "writable":
		return p.Writable, true
	case "destroyed":
		return p.Destroyed, true
	case "writableEnded", "readableEnded":
		return p.ended, true
	case "writableFinished":
		return p.ended, true
	case "readableEncoding":
		if p.Encoding == "" {
			return rt.Null, true
		}
		return p.Encoding, true
	}
	return nil, false
}

// SetField assigns the readable/writable flags; other names are not stored.
func (p *PassThrough) SetField(name string, v rt.Value) bool {
	switch name {
	case "readable":
		p.Readable = rt.Truthy(v)
		return true
	case "writable":
		p.Writable = rt.Truthy(v)
		return true
	}
	return false
}

// HasMethod reports the stream methods callable on a dynamic value.
func (p *PassThrough) HasMethod(name string) bool {
	switch name {
	case "write", "end", "destroy", "setEncoding", "pipe", "resume", "pause", "ref", "unref",
		"setDefaultEncoding", "cork", "uncork", "read":
		return true
	}
	return p.EventEmitter.HasMethod(name)
}

// CallMethod calls a stream method on a dynamic value. EventEmitter methods
// that chain return the stream.
func (p *PassThrough) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	arg := func(i int) rt.Value {
		if i < len(args) {
			return args[i]
		}
		return rt.Undefined
	}
	switch name {
	case "write":
		ok := p.Write(arg(0))
		// A trailing callback is called once the chunk is handled.
		for _, a := range args[min(1, len(args)):] {
			if rt.TypeOf(a) == "function" {
				cb := a
				rt.QueueMicrotask(func() { rt.CallDynamic(cb) })
				break
			}
		}
		return ok, true
	case "end":
		var cb rt.Value
		var rest []rt.Value
		for _, a := range args {
			if rt.TypeOf(a) == "function" {
				cb = a
			} else {
				rest = append(rest, a)
			}
		}
		if len(rest) > 0 && (rt.IsNullish(rest[0])) {
			rest = nil
		}
		if cb != nil {
			p.EventEmitter.Once("finish", cb)
		}
		p.End(rest...)
		return p, true
	case "destroy":
		p.Destroy(args...)
		return p, true
	case "setEncoding":
		p.SetEncoding(rt.ToString(arg(0)))
		return p, true
	case "setDefaultEncoding", "resume", "pause", "ref", "unref", "cork", "uncork":
		return p, true
	case "read":
		return rt.Null, true
	case "pipe":
		dst := arg(0)
		p.EventEmitter.On("data", func(chunk rt.Value) { rt.CallMethod(dst, "write", chunk) })
		p.EventEmitter.On("end", func() { rt.CallMethod(dst, "end") })
		return dst, true
	}
	res, ok := p.EventEmitter.CallMethod(name, args...)
	if ok && res == rt.Value(p.EventEmitter) {
		return p, true
	}
	return res, ok
}
