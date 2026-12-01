package readline

import (
	"errors"
	"io"
	"sync"

	"scriptgo/rt"
)

// streamReader reads a JS readable stream (anything with on("data") and
// on("end")) as an io.Reader: chunks arrive on the JS thread and are
// buffered for the line scanner, which reads off the JS thread.
type streamReader struct {
	mu   sync.Mutex
	cond *sync.Cond
	buf  []byte
	done bool
	err  error
}

func newStreamReader(src rt.Value) *streamReader {
	s := &streamReader{}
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
	rt.CallMethod(src, "on", "data", func(chunk rt.Value) {
		switch x := chunk.(type) {
		case string:
			push([]byte(x), false, nil)
		case *rt.Bytes:
			push(append([]byte(nil), x.Data...), false, nil)
		default:
			push([]byte(rt.ToString(chunk)), false, nil)
		}
	})
	rt.CallMethod(src, "on", "end", func() { push(nil, true, nil) })
	rt.CallMethod(src, "on", "close", func() { push(nil, true, nil) })
	rt.CallMethod(src, "on", "error", func(e rt.Value) { push(nil, true, errors.New(rt.ToString(rt.GetProp(e, "message")))) })
	return s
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
