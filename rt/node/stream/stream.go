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
	chunks        []rt.Value
	readBuf       []rt.Value
	ended         bool
	paused        bool
	fromScheduled bool
	sink          io.WriteCloser
	Encoding      string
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

func NewPassThrough(_ ...rt.Value) *PassThrough {
	return &PassThrough{EventEmitter: events.NewEventEmitter(), Readable: true, Writable: true}
}

func NewReadable(_ ...rt.Value) *Readable {
	return &PassThrough{EventEmitter: events.NewEventEmitter(), Readable: true}
}

func (p *PassThrough) Pause() *PassThrough {
	p.paused = true
	return p
}

func (p *PassThrough) Resume() *PassThrough {
	p.paused = false
	if len(p.readBuf) > 0 && p.ListenerCount("data") > 0 {
		pending := p.readBuf
		p.readBuf = nil
		for _, c := range pending {
			p.Emit("data", c)
		}
	}
	return p
}

func (p *PassThrough) IsPaused() bool {
	return p.paused
}

// Read pops buffered chunks (returning a Buffer/string or null when empty).
func (p *PassThrough) Read(_ ...rt.Value) rt.Value {
	if len(p.readBuf) == 0 {
		return rt.Null
	}
	chunks := p.readBuf
	p.readBuf = nil
	if p.Encoding != "" {
		var out []byte
		for _, c := range chunks {
			switch x := c.(type) {
			case string:
				out = append(out, x...)
			case *rt.Bytes:
				out = append(out, x.Data...)
			default:
				out = append(out, rt.ToString(c)...)
			}
		}
		return string(out)
	}
	var out []byte
	for _, c := range chunks {
		switch x := c.(type) {
		case string:
			out = append(out, x...)
		case *rt.Bytes:
			out = append(out, x.Data...)
		default:
			if len(chunks) == 1 {
				return c
			}
			out = append(out, rt.ToString(c)...)
		}
	}
	return rt.BytesFromSlice(out, true)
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

func (p *PassThrough) Write(chunk rt.Value, rest ...rt.Value) bool {
	var cb rt.Value
	for _, a := range rest {
		if rt.TypeOf(a) == "function" {
			cb = a
			break
		}
	}
	if p.sink != nil {
		var err error
		switch x := chunk.(type) {
		case string:
			_, err = p.sink.Write([]byte(x))
		case *rt.Bytes:
			_, err = p.sink.Write(x.Data)
		default:
			_, err = p.sink.Write([]byte(rt.ToString(chunk)))
		}
		if cb != nil {
			if err != nil {
				jsErr := rt.ErrorFromGo(err)
				rt.QueueMicrotask(func() { rt.CallDynamic(cb, jsErr) })
			} else {
				rt.QueueMicrotask(func() { rt.CallDynamic(cb) })
			}
		}
		return err == nil
	}
	p.chunks = append(p.chunks, chunk)
	if p.ListenerCount("data") > 0 && !p.paused {
		p.Emit("data", chunk)
	} else {
		p.readBuf = append(p.readBuf, chunk)
	}
	if cb != nil {
		rt.QueueMicrotask(func() { rt.CallDynamic(cb) })
	}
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

// ReadableFrom creates a Readable stream from an iterable (Array, generator, etc.).
func ReadableFrom(src rt.Value, _ ...rt.Value) *Readable {
	items := rt.IterValues(src)
	r := NewReadable()
	r.chunks = append([]rt.Value(nil), items...)
	r.readBuf = append([]rt.Value(nil), items...)
	r.OnListen = func(event string) {
		if event != "data" || r.fromScheduled {
			return
		}
		r.fromScheduled = true
		rt.QueueMicrotask(func() {
			pending := r.readBuf
			r.readBuf = nil
			for _, it := range pending {
				if r.Destroyed {
					return
				}
				r.Emit("data", it)
			}
			if !r.Destroyed && !r.ended {
				r.End()
			}
		})
	}
	return r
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
	case "write", "end", "destroy", "setEncoding", "pipe", "resume", "pause", "isPaused", "ref", "unref",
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
		var rest []rt.Value
		if len(args) > 1 {
			rest = args[1:]
		}
		return p.Write(arg(0), rest...), true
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
	case "pause":
		return p.Pause(), true
	case "resume":
		return p.Resume(), true
	case "isPaused":
		return p.IsPaused(), true
	case "setDefaultEncoding", "ref", "unref", "cork", "uncork":
		return p, true
	case "read":
		return p.Read(args...), true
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
