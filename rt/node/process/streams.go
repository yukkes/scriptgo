package process

import (
	"io"
	"os"
	"sync"

	"golang.org/x/term"

	"scriptgo/rt"
	nodeevents "scriptgo/rt/node/events"
	"scriptgo/rt/node/stream"
)

// StreamWriter is process.stdout / process.stderr. Its write member is a
// replaceable function value (programs wrap process.stdout.write), reached
// through GetField/SetField/CallMethod.
type StreamWriter struct {
	*nodeevents.EventEmitter
	f              *os.File
	write          rt.Value
	on             rt.Value
	Fd             float64
	Columns        float64
	Rows           float64
	IsTTY          bool
	WritableLength float64
	Writable       bool
}

func newStreamWriter(f *os.File) *StreamWriter {
	s := &StreamWriter{EventEmitter: nodeevents.NewEventEmitter(), f: f, Fd: float64(f.Fd()), Writable: true}
	s.IsTTY = term.IsTerminal(int(f.Fd()))
	s.Columns, s.Rows = 80, 24
	if s.IsTTY {
		if w, h, err := term.GetSize(int(f.Fd())); err == nil {
			s.Columns, s.Rows = float64(w), float64(h)
		}
	}
	s.write = func(args ...rt.Value) rt.Value {
		if len(args) == 0 {
			return true
		}
		return s.rawWrite(args[0], args[1:]...)
	}
	return s
}

func (s *StreamWriter) onFunc() rt.Value {
	if s.on == nil {
		s.on = func(args ...rt.Value) rt.Value {
			return s.rawOn(argStr(args, 0), argVal(args, 1))
		}
	}
	return s.on
}

// rawWrite writes chunk to the file and calls a trailing callback, like
// stream.write(chunk, encoding?, callback?).
func (s *StreamWriter) rawWrite(chunk rt.Value, rest ...rt.Value) bool {
	switch x := chunk.(type) {
	case string:
		_, _ = io.WriteString(s.f, rt.UTF8(x))
	case *rt.Bytes:
		_, _ = s.f.Write(x.Data)
	default:
		_, _ = io.WriteString(s.f, rt.ToString(chunk))
	}
	for _, r := range rest {
		if rt.TypeOf(r) == "function" {
			cb := r
			rt.QueueMicrotask(func() { rt.CallDynamic(cb, rt.Null) })
			break
		}
	}
	return true
}

// Write calls the current write function (for Go callers).
func (s *StreamWriter) Write(chunk rt.Value, rest ...rt.Value) bool {
	return rt.Truthy(rt.CallDynamic(s.write, append([]rt.Value{chunk}, rest...)...))
}

func (s *StreamWriter) GetField(name string) (rt.Value, bool) {
	switch name {
	case "write":
		return s.write, true
	case "on":
		return s.onFunc(), true
	case "fd":
		return s.Fd, true
	case "columns":
		return s.Columns, true
	case "rows":
		return s.Rows, true
	case "isTTY":
		return s.IsTTY, true
	case "writableLength":
		return s.WritableLength, true
	case "writable":
		return s.Writable, true
	}
	return nil, false
}

func (s *StreamWriter) SetField(name string, v rt.Value) bool {
	switch name {
	case "write":
		s.write = v
	case "on":
		s.on = v
	case "isTTY":
		// Tests set it (Object.defineProperty(process.stdout, "isTTY", ...)).
		s.IsTTY = rt.Truthy(v)
	case "columns":
		s.Columns = rt.ToNumber(v)
	case "rows":
		s.Rows = rt.ToNumber(v)
	default:
		return false
	}
	return true
}

func (s *StreamWriter) HasMethod(name string) bool {
	return name == "write" || name == "on" || s.EventEmitter.HasMethod(name)
}

func (s *StreamWriter) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	switch name {
	case "write":
		return rt.CallDynamic(s.write, args...), true
	case "on":
		return rt.CallDynamic(s.onFunc(), args...), true
	case "addListener":
		return s.On(argStr(args, 0), argVal(args, 1)), true
	case "once":
		return s.Once(argStr(args, 0), argVal(args, 1)), true
	case "off", "removeListener":
		return s.Off(argStr(args, 0), argVal(args, 1)), true
	case "getWindowSize":
		return s.GetWindowSize(), true
	}
	if res, ok := s.EventEmitter.CallMethod(name, args...); ok {
		if res == rt.Value(s.EventEmitter) {
			res = s
		}
		return res, true
	}
	return nil, false
}

func argStr(args []rt.Value, i int) string {
	if i < len(args) {
		return rt.ToString(args[i])
	}
	return ""
}

func argVal(args []rt.Value, i int) rt.Value {
	if i < len(args) {
		return args[i]
	}
	return rt.Undefined
}

func (s *StreamReader) HasMethod(name string) bool {
	switch name {
	case "setRawMode", "setEncoding", "resume", "pause", "ref", "unref":
		return true
	}
	return s.EventEmitter.HasMethod(name)
}

func (s *StreamReader) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	switch name {
	case "on":
		return rt.CallDynamic(s.onFunc(), args...), true
	case "addListener":
		return s.On(argStr(args, 0), argVal(args, 1)), true
	case "once":
		return s.Once(argStr(args, 0), argVal(args, 1)), true
	case "off", "removeListener":
		return s.Off(argStr(args, 0), argVal(args, 1)), true
	case "setRawMode":
		return s.SetRawMode(rt.Truthy(argVal(args, 0))), true
	case "setEncoding":
		return s.SetEncoding(argStr(args, 0)), true
	case "resume":
		return s.Resume(), true
	case "pause":
		return s.Pause(), true
	case "ref":
		return s.Ref(), true
	case "unref":
		return s.Unref(), true
	}
	if res, ok := s.EventEmitter.CallMethod(name, args...); ok {
		if res == rt.Value(s.EventEmitter) {
			res = s
		}
		return res, true
	}
	return nil, false
}

// GetWindowSize is stream.getWindowSize().
func (s *StreamWriter) GetWindowSize() *rt.Array[float64] {
	return rt.NewArray(s.Columns, s.Rows)
}

// The EventEmitter methods return the stream so calls chain.
func (s *StreamWriter) rawOn(event string, fn rt.Value) *StreamWriter {
	s.EventEmitter.On(event, fn)
	if event == "resize" {
		watchResize()
	}
	return s
}
func (s *StreamWriter) On(event string, fn rt.Value) *StreamWriter {
	if s.on != nil {
		rt.CallDynamic(s.on, event, fn)
		return s
	}
	return s.rawOn(event, fn)
}
func (s *StreamWriter) Once(event string, fn rt.Value) *StreamWriter {
	s.EventEmitter.Once(event, fn)
	if event == "resize" {
		watchResize()
	}
	return s
}
func (s *StreamWriter) Off(event string, fn rt.Value) *StreamWriter {
	s.EventEmitter.Off(event, fn)
	return s
}
func (s *StreamWriter) RemoveListener(event string, fn rt.Value) *StreamWriter {
	s.EventEmitter.RemoveListener(event, fn)
	return s
}

var resizeOnce sync.Once

// watchResize delivers terminal size changes (SIGWINCH) as "resize" events
// on stdout and stderr, as Node does.
func watchResize() {
	resizeOnce.Do(func() {
		ch := make(chan os.Signal, 1)
		notifyResize(ch)
		go func() {
			for range ch {
				rt.Post(func() {
					for _, s := range []*StreamWriter{Stdout, Stderr} {
						if !s.IsTTY {
							continue
						}
						if w, h, err := term.GetSize(int(s.f.Fd())); err == nil {
							s.Columns, s.Rows = float64(w), float64(h)
						}
						s.Emit("resize")
					}
				})
			}
		}()
	})
}

// StreamReader is process.stdin: data is read on a background goroutine
// while a "data" listener is attached and the stream is not paused.
type StreamReader struct {
	*nodeevents.EventEmitter
	f        *os.File
	on       rt.Value
	Fd       float64
	IsTTY    bool
	IsRaw    bool
	encoding string
	flowing  bool
	reading  bool
	ended    bool
	paused   bool
	queued   []rt.Value
	rawState *term.State
	view     *stream.PassThrough
}

func newStreamReader(f *os.File) *StreamReader {
	return &StreamReader{
		EventEmitter: nodeevents.NewEventEmitter(),
		f:            f,
		Fd:           float64(f.Fd()),
		IsTTY:        term.IsTerminal(int(f.Fd())),
	}
}

func (s *StreamReader) onFunc() rt.Value {
	if s.on == nil {
		s.on = func(args ...rt.Value) rt.Value {
			return s.rawOn(argStr(args, 0), argVal(args, 1))
		}
	}
	return s.on
}

// SetRawMode switches the terminal in or out of raw mode.
func (s *StreamReader) SetRawMode(raw bool) *StreamReader {
	if !s.IsTTY || raw == s.IsRaw {
		return s
	}
	fd := int(s.f.Fd())
	if raw {
		st, err := term.MakeRaw(fd)
		if err != nil {
			rt.Throw(rt.ErrorFromGo(err))
		}
		s.rawState = st
		restoreOnExit(func() { _ = term.Restore(fd, st) })
	} else if s.rawState != nil {
		_ = term.Restore(fd, s.rawState)
		s.rawState = nil
	}
	s.IsRaw = raw
	return s
}

func (s *StreamReader) SetEncoding(enc string) *StreamReader { s.encoding = enc; return s }

// Resume starts (or restarts) delivering data.
func (s *StreamReader) Resume() *StreamReader {
	s.paused = false
	s.flowing = true
	s.startReading()
	for len(s.queued) > 0 && !s.paused {
		chunk := s.queued[0]
		s.queued = s.queued[1:]
		s.Emit("data", chunk)
	}
	return s
}

// Pause stops delivering data; buffered chunks wait for Resume. A paused
// stdin does not keep the process alive.
func (s *StreamReader) Pause() *StreamReader {
	s.paused = true
	s.flowing = false
	if s.reading {
		s.reading = false
		rt.UnrefHandle()
	}
	return s
}

func (s *StreamReader) Ref() *StreamReader   { return s }
func (s *StreamReader) Unref() *StreamReader { return s }

func (s *StreamReader) rawOn(event string, fn rt.Value) *StreamReader {
	s.EventEmitter.On(event, fn)
	if event == "data" || event == "readable" {
		s.Resume()
	}
	return s
}
func (s *StreamReader) On(event string, fn rt.Value) *StreamReader {
	if s.on != nil {
		rt.CallDynamic(s.on, event, fn)
		return s
	}
	return s.rawOn(event, fn)
}
func (s *StreamReader) AddListener(event string, fn rt.Value) *StreamReader { return s.On(event, fn) }
func (s *StreamReader) Once(event string, fn rt.Value) *StreamReader {
	s.EventEmitter.Once(event, fn)
	if event == "data" || event == "readable" {
		s.Resume()
	}
	return s
}
func (s *StreamReader) Off(event string, fn rt.Value) *StreamReader {
	s.EventEmitter.Off(event, fn)
	return s
}
func (s *StreamReader) RemoveListener(event string, fn rt.Value) *StreamReader {
	s.EventEmitter.RemoveListener(event, fn)
	return s
}

var stdinLoop sync.Once

// startReading keeps the event loop alive while stdin is flowing and runs
// one background reader for the life of the process.
func (s *StreamReader) startReading() {
	if s.ended || s.reading {
		return
	}
	s.reading = true
	rt.RefHandle()
	stdinLoop.Do(func() {
		go func() {
			buf := make([]byte, 64*1024)
			for {
				n, err := s.f.Read(buf)
				if n > 0 {
					data := append([]byte(nil), buf[:n]...)
					rt.Post(func() { s.deliver(data) })
				}
				if err != nil {
					rt.Post(func() {
						s.ended = true
						if s.reading {
							s.reading = false
							rt.UnrefHandle()
						}
						s.Emit("end")
						s.Emit("close")
					})
					return
				}
			}
		}()
	})
}

func (s *StreamReader) deliver(data []byte) {
	var chunk rt.Value = rt.BytesFromSlice(data, true)
	if s.encoding != "" {
		chunk = string(data)
	}
	if s.paused {
		s.queued = append(s.queued, chunk)
		return
	}
	s.Emit("data", chunk)
}

func (s *StreamReader) GetField(name string) (rt.Value, bool) {
	switch name {
	case "on":
		return s.onFunc(), true
	case "fd":
		return s.Fd, true
	case "isTTY":
		return s.IsTTY, true
	case "isRaw":
		return s.IsRaw, true
	}
	return nil, false
}
func (s *StreamReader) SetField(name string, v rt.Value) bool {
	switch name {
	case "on":
		s.on = v
	case "isTTY":
		s.IsTTY = rt.Truthy(v)
	default:
		return false
	}
	return true
}

var (
	restoreMu  sync.Mutex
	restorers  []func()
	restoreSet sync.Once
)

// restoreOnExit runs fn when the process exits so the terminal is not left
// in raw mode.
func restoreOnExit(fn func()) {
	restoreMu.Lock()
	restorers = append(restorers, fn)
	restoreMu.Unlock()
	restoreSet.Do(func() {
		rt.AtExit(func() {
			restoreMu.Lock()
			defer restoreMu.Unlock()
			for _, r := range restorers {
				r()
			}
		})
	})
}

// ViewAs lets process.stdin be passed where a stream.Readable is declared
// (`process.stdin as Readable`): the view forwards each event of stdin a
// listener is added for, and subscribing to "data" starts reading stdin as
// it would on stdin itself.
func (s *StreamReader) ViewAs(zero any) (rt.Value, bool) {
	if _, ok := zero.(*stream.PassThrough); !ok {
		return nil, false
	}
	if s.view == nil {
		v := stream.NewPassThrough()
		v.Writable = false
		forwarded := map[string]bool{}
		v.OnListen = func(event string) {
			if forwarded[event] {
				return
			}
			forwarded[event] = true
			s.On(event, func(args ...rt.Value) { v.Emit(event, args...) })
		}
		s.view = v
	}
	return s.view, true
}
