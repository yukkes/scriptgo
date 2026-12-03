// Package readline implements Node.js node:readline.
package readline

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"strings"
	"sync"

	"scriptgo/rt"
	nodeevents "scriptgo/rt/node/events"
)

// Interface reads lines from an input stream (default stdin) and emits them
// as "line" events, answers question(), and iterates lines with for await.
type Interface struct {
	*nodeevents.EventEmitter
	r             io.Reader
	streamSrc     rt.Value
	streamDataFn  rt.Value
	streamEndFn   rt.Value
	streamCloseFn rt.Value
	streamErrFn   rt.Value
	streamBuf     []byte
	streamCR      bool
	streamEnded   bool
	inVal         rt.Value
	out           io.Writer
	prompt        string
	closed        bool
	reading       bool
	rawSet        bool
	pending       []*pendingQuestion
	Terminal      bool
	Line          string
	once          sync.Once
}

func writerOf(v rt.Value) io.Writer {
	if w, ok := v.(io.Writer); ok {
		return w
	}
	if rt.IsNullish(v) {
		return nil
	}
	// A stream object with a write method (e.g. process.stdout).
	return writerFunc(func(p []byte) (int, error) {
		rt.CallMethod(v, "write", string(p))
		return len(p), nil
	})
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func readerOf(v rt.Value) (io.Reader, bool) {
	switch x := v.(type) {
	case string:
		return strings.NewReader(x), false
	case *rt.Bytes:
		return strings.NewReader(string(x.Data)), false
	case io.Reader:
		return x, false
	}
	if rt.HasMethod(v, "on") {
		return nil, true
	}
	return os.Stdin, false
}

// attachStream hooks a JS readable stream directly on the JS thread so
// "line" events are delivered synchronously during "data"/"end", before
// downstream "close" events (such as child_process close) can fire.
func (rl *Interface) attachStream(src rt.Value, onCtrlC func()) {
	rl.streamSrc = src
	rl.streamDataFn = func(chunk rt.Value) {
		if rl.closed {
			return
		}
		var b []byte
		switch x := chunk.(type) {
		case string:
			b = []byte(x)
		case *rt.Bytes:
			b = x.Data
		default:
			b = []byte(rt.ToString(chunk))
		}
		if onCtrlC != nil && bytes.IndexByte(b, 0x03) >= 0 {
			onCtrlC()
			return
		}
		rl.streamBuf = append(rl.streamBuf, b...)
		if rl.reading {
			rl.drainStream(false)
		}
	}
	onEnd := func() {
		rl.streamEnded = true
		if rl.reading && !rl.closed {
			rl.drainStream(true)
			rt.Post(func() { rl.Close() })
		}
	}
	rl.streamEndFn = onEnd
	rl.streamCloseFn = onEnd
	rl.streamErrFn = func(rt.Value) { onEnd() }
	rt.CallMethod(src, "on", "data", rl.streamDataFn)
	rt.CallMethod(src, "on", "end", rl.streamEndFn)
	rt.CallMethod(src, "on", "close", rl.streamCloseFn)
	rt.CallMethod(src, "on", "error", rl.streamErrFn)
}

func (rl *Interface) detachStream() {
	src := rl.streamSrc
	if src == nil {
		return
	}
	rl.streamSrc = nil
	if rt.HasMethod(src, "off") {
		rt.CallMethod(src, "off", "data", rl.streamDataFn)
		rt.CallMethod(src, "off", "end", rl.streamEndFn)
		rt.CallMethod(src, "off", "close", rl.streamCloseFn)
		rt.CallMethod(src, "off", "error", rl.streamErrFn)
	} else if rt.HasMethod(src, "removeListener") {
		rt.CallMethod(src, "removeListener", "data", rl.streamDataFn)
		rt.CallMethod(src, "removeListener", "end", rl.streamEndFn)
		rt.CallMethod(src, "removeListener", "close", rl.streamCloseFn)
		rt.CallMethod(src, "removeListener", "error", rl.streamErrFn)
	}
	if rt.HasMethod(src, "pause") {
		rt.CallMethod(src, "pause")
	}
}

func (rl *Interface) drainStream(eof bool) {
	if rl.streamCR && len(rl.streamBuf) > 0 {
		if rl.streamBuf[0] == '\n' {
			rl.streamBuf = rl.streamBuf[1:]
		}
		rl.streamCR = false
	}
	for !rl.closed {
		idx := bytes.IndexAny(rl.streamBuf, "\r\n")
		if idx < 0 {
			break
		}
		line := string(rl.streamBuf[:idx])
		if rl.streamBuf[idx] == '\r' {
			if idx+1 < len(rl.streamBuf) {
				if rl.streamBuf[idx+1] == '\n' {
					rl.streamBuf = rl.streamBuf[idx+2:]
				} else {
					rl.streamBuf = rl.streamBuf[idx+1:]
				}
			} else {
				rl.streamBuf = rl.streamBuf[:0]
				rl.streamCR = true
			}
		} else {
			rl.streamBuf = rl.streamBuf[idx+1:]
		}
		rl.deliver(line)
	}
	if eof && !rl.closed && len(rl.streamBuf) > 0 {
		line := string(rl.streamBuf)
		rl.streamBuf = rl.streamBuf[:0]
		rl.deliver(line)
	}
}

// CreateInterface is readline.createInterface({ input, output, terminal, prompt }).
func CreateInterface(opts ...rt.Value) *Interface {
	rl := &Interface{EventEmitter: nodeevents.NewEventEmitter(), r: os.Stdin, prompt: "> "}
	if len(opts) > 0 && !rt.IsNullish(opts[0]) {
		o := opts[0]
		outVal := rt.GetProp(o, "output")
		rl.out = writerOf(outVal)
		termOpt := rt.GetProp(o, "terminal")
		if !rt.IsUndefined(termOpt) {
			rl.Terminal = rt.Truthy(termOpt)
		} else if !rt.IsNullish(outVal) {
			rl.Terminal = rt.Truthy(rt.GetProp(outVal, "isTTY"))
		}
		if p := rt.GetProp(o, "prompt"); !rt.IsNullish(p) {
			rl.prompt = rt.ToString(p)
		}
		if in := rt.GetProp(o, "input"); !rt.IsNullish(in) {
			rl.inVal = in
			var onCtrlC func()
			if rl.Terminal {
				onCtrlC = func() {
					if rl.ListenerCount("SIGINT") > 0 {
						rl.Emit("SIGINT")
					} else {
						rl.Close()
					}
				}
				if rt.HasProp(in, "setRawMode") && rt.TypeOf(rt.GetProp(in, "setRawMode")) == "function" {
					rt.CallMethod(in, "setRawMode", true)
					rl.rawSet = true
				}
			}
			r, isStream := readerOf(in)
			if isStream {
				rl.r = nil
				rl.attachStream(in, onCtrlC)
			} else {
				rl.r = r
			}
		}
	}
	return rl
}

// start begins reading lines; JS streams deliver synchronously on the JS
// thread, while io.Reader inputs scan on a background goroutine.
func (rl *Interface) start() {
	rl.once.Do(func() {
		if rl.closed {
			return
		}
		rl.reading = true
		rt.RefHandle()
		if rl.streamSrc != nil {
			rl.drainStream(rl.streamEnded)
			if rl.streamEnded {
				rt.Post(func() { rl.Close() })
			}
			return
		}
		go func() {
			sc := bufio.NewScanner(rl.r)
			sc.Buffer(make([]byte, 64*1024), 64*1024*1024)
			for sc.Scan() {
				line := sc.Text()
				rt.Post(func() { rl.deliver(line) })
			}
			rt.Post(func() { rl.Close() })
		}()
	})
}

// pendingQuestion is a question() waiting for its line; an aborted one is
// skipped.
type pendingQuestion struct {
	answer  func(string)
	aborted bool
}

func (rl *Interface) deliver(line string) {
	if rl.closed {
		return
	}
	rl.Line = ""
	for len(rl.pending) > 0 {
		q := rl.pending[0]
		rl.pending = rl.pending[1:]
		if !q.aborted {
			q.answer(line)
			return
		}
	}
	rl.Emit("line", line)
}

// On registers a listener; a "line" listener starts reading input.
func (rl *Interface) On(event string, fn rt.Value) *Interface {
	rl.EventEmitter.On(event, fn)
	if event == "line" {
		rl.start()
	}
	return rl
}

func (rl *Interface) Once(event string, fn rt.Value) *Interface {
	rl.EventEmitter.Once(event, fn)
	if event == "line" {
		rl.start()
	}
	return rl
}

func (rl *Interface) Off(event string, fn rt.Value) *Interface {
	rl.EventEmitter.Off(event, fn)
	return rl
}

func (rl *Interface) RemoveListener(event string, fn rt.Value) *Interface {
	rl.EventEmitter.RemoveListener(event, fn)
	return rl
}

// Question writes query and resolves with (or calls back with) the next line.
func (rl *Interface) Question(query string, args ...rt.Value) *rt.Promise[string] {
	p := rt.NewPromise[string]()
	var callback rt.Value
	for _, a := range args {
		if rt.TypeOf(a) == "function" {
			callback = a
		}
	}
	if rl.closed {
		e := rt.NewError("readline was closed")
		e.Code = "ERR_USE_AFTER_CLOSE"
		p.Reject(e)
		return p
	}
	// readline/promises: { signal } rejects the question with an AbortError.
	var signal *rt.AbortSignal
	for _, a := range args {
		if rt.TypeOf(a) == "object" {
			signal, _ = rt.GetProp(a, "signal").(*rt.AbortSignal)
		}
	}
	abortError := func() rt.Value {
		e := rt.NewError("The operation was aborted")
		e.Name = "AbortError"
		e.Code = "ABORT_ERR"
		rt.SetProp(e, "cause", signal.Reason)
		return e
	}
	if signal != nil && signal.Aborted {
		p.Reject(abortError())
		return p
	}
	if rl.out != nil {
		_, _ = io.WriteString(rl.out, query)
	}
	q := &pendingQuestion{}
	var onAbort func()
	q.answer = func(line string) {
		if signal != nil {
			signal.RemoveEventListener("abort", onAbort)
		}
		if callback != nil {
			rt.CallDynamic(callback, line)
		}
		p.Resolve(line)
	}
	if signal != nil {
		onAbort = func() {
			q.aborted = true
			p.Reject(abortError())
		}
		signal.AddEventListener("abort", onAbort)
	}
	rl.pending = append(rl.pending, q)
	rl.start()
	return p
}

// SetPrompt and Prompt manage the interactive prompt.
func (rl *Interface) SetPrompt(p string) { rl.prompt = p }
func (rl *Interface) GetPrompt() string  { return rl.prompt }
func (rl *Interface) Prompt(_ ...rt.Value) {
	if rl.out != nil {
		_, _ = io.WriteString(rl.out, rl.prompt)
	}
	rl.start()
}

// Write writes data to the output.
func (rl *Interface) Write(data rt.Value, _ ...rt.Value) {
	if rl.out != nil && !rt.IsNullish(data) {
		_, _ = io.WriteString(rl.out, rt.ToString(data))
	}
}

func (rl *Interface) Pause() *Interface  { return rl }
func (rl *Interface) Resume() *Interface { return rl }

// Close ends the interface and emits "close" once.
func (rl *Interface) Close() {
	if rl.closed {
		return
	}
	rl.closed = true
	rl.detachStream()
	if rl.rawSet && rl.inVal != nil {
		rl.rawSet = false
		if rt.HasProp(rl.inVal, "setRawMode") && rt.TypeOf(rt.GetProp(rl.inVal, "setRawMode")) == "function" {
			rt.CallMethod(rl.inVal, "setRawMode", false)
		}
	}
	if rl.reading {
		rl.reading = false
		rt.UnrefHandle()
	}
	rl.Emit("close")
}

func (rl *Interface) AsyncIterator() *rt.AsyncGenerator[string] { return rl.Lines() }

// Lines returns an AsyncGenerator yielding each line without blocking the JS loop.
func (rl *Interface) Lines() *rt.AsyncGenerator[string] {
	if rl.streamSrc != nil {
		return rt.NewAsyncGenerator(func(yield func(string)) {
			var queue []string
			var closed bool
			var wake func()
			notify := func() {
				if wake != nil {
					w := wake
					wake = nil
					w()
				}
			}
			rl.On("close", func() {
				closed = true
				notify()
			})
			rl.On("line", func(line string) {
				queue = append(queue, line)
				notify()
			})
			if rl.closed {
				closed = true
			}
			for {
				if len(queue) > 0 {
					line := queue[0]
					queue = queue[1:]
					yield(line)
					continue
				}
				if closed {
					return
				}
				p := rt.NewPromise[rt.Void]()
				wake = func() { p.Resolve(rt.Void{}) }
				rt.Await(p)
			}
		})
	}
	return rt.NewAsyncGenerator(func(yield func(string)) {
		sc := bufio.NewScanner(rl.r)
		sc.Buffer(make([]byte, 64*1024), 64*1024*1024)
		for !rl.closed {
			res := rt.Await(rt.Async(func() (rt.Opt[string], error) {
				if sc.Scan() {
					return rt.Some(sc.Text()), nil
				}
				return rt.None[string](), sc.Err()
			}))
			if !res.Ok {
				break
			}
			yield(res.V)
		}
	})
}
