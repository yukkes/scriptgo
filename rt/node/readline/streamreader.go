package readline

import (
	"bytes"
	"errors"
	"io"
	"sync"

	"scriptgo/rt"
)

// streamReader reads a JS readable stream (anything with on("data") and
// on("end")) as an io.Reader: chunks arrive on the JS thread and are
// buffered for the line scanner, which reads off the JS thread.
type streamReader struct {
	mu      sync.Mutex
	cond    *sync.Cond
	buf     []byte
	done    bool
	closed  bool
	err     error
	src     rt.Value
	dataFn  rt.Value
	endFn   rt.Value
	closeFn rt.Value
	errFn   rt.Value
}

func newStreamReader(src rt.Value, onCtrlC func()) *streamReader {
	s := &streamReader{src: src}
	s.cond = sync.NewCond(&s.mu)
	push := func(b []byte, end bool, err error) {
		s.mu.Lock()
		s.buf = append(s.buf, b...)
		if end {
			s.done = true
		}
		if err != nil && s.err == nil {
			s.err = err
		}
		s.mu.Unlock()
		s.cond.Broadcast()
	}
	s.dataFn = func(chunk rt.Value) {
		var b []byte
		switch x := chunk.(type) {
		case string:
			b = []byte(x)
		case *rt.Bytes:
			b = append([]byte(nil), x.Data...)
		default:
			b = []byte(rt.ToString(chunk))
		}
		if onCtrlC != nil && bytes.IndexByte(b, 0x03) >= 0 {
			onCtrlC()
			return
		}
		push(b, false, nil)
	}
	s.endFn = func() { push(nil, true, nil) }
	s.closeFn = func() { push(nil, true, nil) }
	s.errFn = func(e rt.Value) { push(nil, true, errors.New(rt.ToString(rt.GetProp(e, "message")))) }
	rt.CallMethod(src, "on", "data", s.dataFn)
	rt.CallMethod(src, "on", "end", s.endFn)
	rt.CallMethod(src, "on", "close", s.closeFn)
	rt.CallMethod(src, "on", "error", s.errFn)
	return s
}

func (s *streamReader) Close() {
	s.mu.Lock()
	already := s.closed
	s.closed = true
	s.done = true
	s.mu.Unlock()
	s.cond.Broadcast()
	if already || s.src == nil {
		return
	}
	if rt.HasMethod(s.src, "off") {
		rt.CallMethod(s.src, "off", "data", s.dataFn)
		rt.CallMethod(s.src, "off", "end", s.endFn)
		rt.CallMethod(s.src, "off", "close", s.closeFn)
		rt.CallMethod(s.src, "off", "error", s.errFn)
	} else if rt.HasMethod(s.src, "removeListener") {
		rt.CallMethod(s.src, "removeListener", "data", s.dataFn)
		rt.CallMethod(s.src, "removeListener", "end", s.endFn)
		rt.CallMethod(s.src, "removeListener", "close", s.closeFn)
		rt.CallMethod(s.src, "removeListener", "error", s.errFn)
	}
	if rt.HasMethod(s.src, "pause") {
		rt.CallMethod(s.src, "pause")
	}
}

func (s *streamReader) Read(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for len(s.buf) == 0 && !s.done {
		s.cond.Wait()
	}
	if len(s.buf) == 0 {
		if s.err != nil {
			return 0, s.err
		}
		return 0, io.EOF
	}
	n := copy(p, s.buf)
	s.buf = s.buf[n:]
	return n, nil
}
