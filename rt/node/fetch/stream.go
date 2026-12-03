package fetch

import (
	"io"
	"sync"

	"scriptgo/rt"
)

// ReadableStream is the Web ReadableStream of bytes built from an
// underlying source ({ start, pull, cancel }). Its source methods run on the
// JS thread; its chunks are read off it (a Response body read, or a Go SDK
// reading the body of a response a JS fetch returned), so the queue is
// guarded by a mutex and readers wait on a condition variable.
type ReadableStream struct {
	mu      sync.Mutex
	cond    *sync.Cond
	queue   [][]byte
	closed  bool
	err     rt.Value // set when errored
	source  rt.Value
	started bool
	pulling bool
	hasPull bool
	hasCan  bool
	done    bool // cancelled or fully read
	ctrl    *StreamController
	gen     *rt.AsyncGenerator[*rt.Bytes]
	partial []byte // rest of a chunk io.Reader returned in part
}

// StreamController is the ReadableStreamDefaultController a source is given.
type StreamController struct{ s *ReadableStream }

// NewReadableStream is `new ReadableStream(source)`; it calls source.start.
func NewReadableStream(args ...rt.Value) *ReadableStream {
	s := &ReadableStream{source: rt.Undefined}
	s.cond = sync.NewCond(&s.mu)
	s.ctrl = &StreamController{s: s}
	if len(args) > 0 && !rt.IsNullish(args[0]) {
		s.source = args[0]
		s.hasPull = s.hasSource("pull")
		s.hasCan = s.hasSource("cancel")
	}
	if s.hasSource("start") {
		var res rt.Value
		rt.Try(func() {
			res = rt.CallMethod(s.source, "start", s.ctrl)
		}, func(e rt.Value) {
			s.fail(e)
		}, nil)
		if rt.OnSettled(res, func(v rt.Value, rejected bool) {
			if rejected {
				s.fail(v)
			}
			s.mu.Lock()
			s.started = true
			s.cond.Broadcast()
			s.mu.Unlock()
		}) {
			return s
		}
	}
	s.started = true
	return s
}

// StreamFromBytes is a stream that yields b and closes.
func StreamFromBytes(b []byte) *ReadableStream {
	s := NewReadableStream()
	if len(b) > 0 {
		s.queue = append(s.queue, b)
	}
	s.closed = true
	return s
}

func (s *ReadableStream) hasSource(name string) bool {
	return !rt.IsNullish(s.source) && rt.TypeOf(rt.GetProp(s.source, name)) == "function"
}

func (s *ReadableStream) fail(e rt.Value) {
	s.mu.Lock()
	if s.err == nil && !s.closed {
		s.err = e
		s.queue = nil
	}
	s.cond.Broadcast()
	s.mu.Unlock()
}

// pull runs source.pull on the JS thread.
func (s *ReadableStream) pull() {
	var res rt.Value
	ok := true
	rt.Try(func() {
		res = rt.CallMethod(s.source, "pull", s.ctrl)
	}, func(e rt.Value) {
		ok = false
		s.fail(e)
	}, nil)
	finish := func() {
		s.mu.Lock()
		s.pulling = false
		s.cond.Broadcast()
		s.mu.Unlock()
	}
	if ok && rt.OnSettled(res, func(v rt.Value, rejected bool) {
		if rejected {
			s.fail(v)
		}
		finish()
	}) {
		return
	}
	finish()
}

// nextChunk blocks (off the JS thread) until a chunk is queued, returning
// nil at the end of the stream.
func (s *ReadableStream) nextChunk() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for {
		if len(s.queue) > 0 {
			c := s.queue[0]
			s.queue = s.queue[1:]
			return c, nil
		}
		if s.err != nil {
			return nil, &rt.Thrown{Value: s.err}
		}
		if s.closed || s.done {
			return nil, nil
		}
		if s.started && !s.pulling && s.hasPull {
			s.pulling = true
			rt.Post(s.pull)
		}
		s.cond.Wait()
	}
}

// Read makes the stream an io.Reader (a Response body).
func (s *ReadableStream) Read(p []byte) (int, error) {
	for len(s.partial) == 0 {
		c, err := s.nextChunk()
		if err != nil {
			return 0, err
		}
		if c == nil {
			return 0, io.EOF
		}
		s.partial = c
	}
	n := copy(p, s.partial)
	s.partial = s.partial[n:]
	return n, nil
}

// Close cancels a stream that was not read to its end (source.cancel).
func (s *ReadableStream) Close() error {
	s.cancel(rt.Undefined, false)
	return nil
}

// cancel ends the stream, discarding what is queued, and calls
// source.cancel(reason) unless the stream had already ended: right away
// when called on the JS thread (reader.cancel()), else posted to it.
func (s *ReadableStream) cancel(reason rt.Value, onJS bool) {
	s.mu.Lock()
	end := s.closed && len(s.queue) == 0 || s.err != nil || s.done
	s.done = true
	s.queue = nil
	s.cond.Broadcast()
	s.mu.Unlock()
	if end || !s.hasCan {
		return
	}
	call := func() { rt.CallMethod(s.source, "cancel", reason) }
	if onJS {
		call()
	} else {
		rt.Post(call)
	}
}

// Cancel is the JS-thread cancel of a reader of the stream
// (reader.cancel(reason)).
func (s *ReadableStream) Cancel(reason ...rt.Value) {
	r := rt.Value(rt.Undefined)
	if len(reason) > 0 {
		r = reason[0]
	}
	s.cancel(r, true)
}

// chunks is the stream as an async generator of its chunks, which serves
// getReader and for await.
func (s *ReadableStream) chunks() *rt.AsyncGenerator[*rt.Bytes] {
	if s.gen == nil {
		s.gen = rt.NewAsyncGenerator(func(yield func(*rt.Bytes)) {
			for {
				c := rt.Await(rt.Async(func() (*rt.Bytes, error) {
					c, err := s.nextChunk()
					if c == nil || err != nil {
						return nil, err
					}
					return rt.BytesFromSlice(c, false), nil
				}))
				if c == nil {
					return
				}
				yield(c)
			}
		})
		s.gen.SetOnCancel(s.Cancel)
	}
	return s.gen
}

func (s *ReadableStream) AsyncIteratorDyn() rt.DynIter { return s.chunks() }

func (s *ReadableStream) GetField(name string) (rt.Value, bool) {
	if name == "locked" {
		return s.gen != nil, true
	}
	return nil, false
}
func (s *ReadableStream) SetField(string, rt.Value) bool { return false }
func (s *ReadableStream) HasMethod(name string) bool {
	return name == "getReader" || name == "cancel"
}
func (s *ReadableStream) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	switch name {
	case "getReader":
		return s.chunks().GetReader(), true
	case "cancel":
		s.Cancel(args...)
		return rt.RunAsyncVoid(func() {}), true
	}
	return nil, false
}

func (c *StreamController) GetField(name string) (rt.Value, bool) {
	if name == "desiredSize" {
		c.s.mu.Lock()
		defer c.s.mu.Unlock()
		if c.s.err != nil {
			return rt.Null, true
		}
		if c.s.closed {
			return 0.0, true
		}
		return float64(1 - len(c.s.queue)), true
	}
	return nil, false
}
func (c *StreamController) SetField(string, rt.Value) bool { return false }
func (c *StreamController) HasMethod(name string) bool {
	return name == "enqueue" || name == "close" || name == "error"
}
func (c *StreamController) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	s := c.s
	arg := rt.Value(rt.Undefined)
	if len(args) > 0 {
		arg = args[0]
	}
	switch name {
	case "enqueue":
		var b []byte
		switch x := arg.(type) {
		case *rt.Bytes:
			b = append([]byte(nil), x.Data...)
		case string:
			b = []byte(x)
		default:
			rt.Throw(rt.NewTypeError("Received non-Uint8Array chunk"))
		}
		s.mu.Lock()
		if s.closed || s.err != nil {
			s.mu.Unlock()
			rt.Throw(rt.NewTypeError("Invalid state: Controller is already closed"))
		}
		if !s.done {
			s.queue = append(s.queue, b)
		}
		s.cond.Broadcast()
		s.mu.Unlock()
		return rt.Undefined, true
	case "close":
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			rt.Throw(rt.NewTypeError("Invalid state: Controller is already closed"))
		}
		s.closed = true
		s.cond.Broadcast()
		s.mu.Unlock()
		return rt.Undefined, true
	case "error":
		s.fail(arg)
		return rt.Undefined, true
	}
	return nil, false
}
