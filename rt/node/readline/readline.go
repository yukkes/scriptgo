// Package readline implements Node.js node:readline line reading.
package readline

import (
	"bufio"
	"io"
	"os"
	"strings"

	"scriptgo/rt"
	"scriptgo/rt/node/events"
)

// Interface reads lines from its input and emits "line" for each and "close"
// at the end. Input is an io.Reader (stdin, fs.ReadStream) read off the JS
// thread, or an event-emitting stream ("data"/"end"), as child stdout is.
type Interface struct {
	*events.EventEmitter
	r         io.Reader
	src       rt.Value
	out       rt.Value
	closed    bool
	started   bool
	partial   string
	queue     []string
	ended     bool
	waiters   []func()
	pending   func(string)
	iterating int
	h         *rt.Handle
	Terminal  bool
	Line      string
}

func CreateInterface(opts ...rt.Value) *Interface {
	rl := &Interface{EventEmitter: events.NewEventEmitter()}
	var in rt.Value = rt.Undefined
	if len(opts) > 0 && !rt.IsNullish(opts[0]) {
		if rt.HasProp(opts[0], "input") {
			in = rt.GetProp(opts[0], "input")
			rl.out = rt.GetProp(opts[0], "output")
		} else {
			in = opts[0]
			if len(opts) > 1 {
				rl.out = opts[1]
			}
		}
	}
	switch x := in.(type) {
	case nil, rt.UndefinedType:
		rl.r = os.Stdin
	case string:
		rl.r = strings.NewReader(x)
	case *rt.Bytes:
		rl.r = strings.NewReader(string(x.Data))
	case io.Reader:
		rl.r = x
	default:
		rl.src = in
	}
	// Like Node, reading starts right away; lines reach listeners attached
	// synchronously after createInterface because delivery is asynchronous.
	rt.QueueMicrotask(rl.start)
	return rl
}

func (rl *Interface) start() {
	if rl.started || rl.closed {
		return
	}
	rl.started = true
	if rl.src != nil {
		rt.CallMethod(rl.src, "on", "data", rt.Value(func(chunk rt.Value) {
			if rt.TypeOf(chunk) == "string" {
				rl.feed(chunk.(string))
			} else if b, ok := chunk.(*rt.Bytes); ok {
				rl.feed(string(b.Data))
			} else {
				rl.feed(rt.ToString(chunk))
			}
		}))
		rt.CallMethod(rl.src, "on", "end", rt.Value(func() { rl.finish() }))
		return
	}
	rl.h = rt.NewHandle()
	r := rl.r
	h := rl.h
	go func() {
		br := bufio.NewReaderSize(r, 64*1024)
		for {
			buf := make([]byte, 64*1024)
			n, err := br.Read(buf)
			if n > 0 {
				s := string(buf[:n])
				h.Post(func() { rl.feed(s) })
			}
			if err != nil {
				h.Post(func() { rl.finish() })
				return
			}
		}
	}()
}

func (rl *Interface) feed(s string) {
	if rl.closed {
		return
	}
	rl.partial += s
	for {
		i := strings.IndexByte(rl.partial, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimSuffix(rl.partial[:i], "\r")
		rl.partial = rl.partial[i+1:]
		rl.deliver(line)
		if rl.closed {
			return
		}
	}
}

func (rl *Interface) deliver(line string) {
	if rl.pending != nil {
		cb := rl.pending
		rl.pending = nil
		cb(line)
		return
	}
	if rl.iterating > 0 || rl.ListenerCount("line") == 0 {
		rl.queue = append(rl.queue, line)
		rl.wake()
	}
	rl.Emit("line", line)
}

func (rl *Interface) wake() {
	ws := rl.waiters
	rl.waiters = nil
	for _, w := range ws {
		w()
	}
}

func (rl *Interface) finish() {
	if rl.ended {
		return
	}
	rl.ended = true
	if rl.partial != "" {
		line := strings.TrimSuffix(rl.partial, "\r")
		rl.partial = ""
		rl.deliver(line)
	}
	rl.Close()
}

// On registers a listener; returns the interface for chaining.
func (rl *Interface) On(event string, fn rt.Value) *Interface {
	rl.EventEmitter.On(event, fn)
	return rl
}

func (rl *Interface) Once(event string, fn rt.Value) *Interface {
	rl.EventEmitter.Once(event, fn)
	return rl
}

func (rl *Interface) Off(event string, fn rt.Value) *Interface {
	rl.EventEmitter.Off(event, fn)
	return rl
}

func (rl *Interface) RemoveListener(event string, fn rt.Value) *Interface { return rl.Off(event, fn) }

func (rl *Interface) Close() {
	if rl.closed {
		return
	}
	rl.closed = true
	if rl.h != nil {
		rl.h.Close()
	}
	rl.wake()
	rl.Emit("close")
}

func (rl *Interface) Pause() *Interface  { return rl }
func (rl *Interface) Resume() *Interface { return rl }

func (rl *Interface) SetPrompt(string)   {}
func (rl *Interface) Prompt(...rt.Value) {}

func (rl *Interface) Write(data rt.Value, _ ...rt.Value) {
	if !rt.IsNullish(rl.out) {
		rt.CallMethod(rl.out, "write", data)
	}
}

func (rl *Interface) writeOut(s string) {
	if rt.IsNullish(rl.out) {
		_, _ = os.Stdout.WriteString(s)
		return
	}
	rt.CallMethod(rl.out, "write", s)
}

// Question writes prompt and passes the next input line to cb.
func (rl *Interface) Question(prompt string, args ...rt.Value) {
	var cb rt.Value = rt.Undefined
	for _, a := range args {
		if rt.TypeOf(a) == "function" {
			cb = a
		}
	}
	rl.ask(prompt, func(line string) {
		if !rt.IsUndefined(cb) {
			rt.CallDynamic(cb, line)
		}
	})
}

func (rl *Interface) ask(prompt string, cb func(string)) {
	rl.writeOut(prompt)
	if len(rl.queue) > 0 {
		line := rl.queue[0]
		rl.queue = rl.queue[1:]
		rt.QueueMicrotask(func() { cb(line) })
		return
	}
	rl.pending = cb
	rl.start()
}

// QuestionAsync is readline/promises question(): it resolves with the next
// line, or rejects with an AbortError when options.signal aborts.
func (rl *Interface) QuestionAsync(prompt string, opts ...rt.Value) *rt.Promise[string] {
	p := rt.NewPromise[string]()
	var signal *rt.AbortSignal
	if len(opts) > 0 && !rt.IsNullish(opts[0]) {
		if s, ok := rt.GetProp(opts[0], "signal").(*rt.AbortSignal); ok {
			signal = s
		}
	}
	if signal != nil && signal.Aborted {
		p.Reject(abortError(signal))
		return p
	}
	settled := false
	rl.ask(prompt, func(line string) {
		if !settled {
			settled = true
			p.Resolve(line)
		}
	})
	if signal != nil {
		signal.AddEventListener("abort", func() {
			if !settled {
				settled = true
				rl.pending = nil
				p.Reject(abortError(signal))
			}
		})
	}
	return p
}

func (rl *Interface) AsyncIterator() *rt.AsyncGenerator[string] { return rl.Lines() }

// Lines returns an AsyncGenerator yielding each line without blocking the JS loop.
func (rl *Interface) Lines() *rt.AsyncGenerator[string] {
	return rt.NewAsyncGenerator(func(yield func(string)) {
		rl.iterating++
		defer func() { rl.iterating-- }()
		for {
			for len(rl.queue) > 0 {
				line := rl.queue[0]
				rl.queue = rl.queue[1:]
				yield(line)
			}
			if rl.closed {
				return
			}
			wait := rt.NewPromise[rt.Void]()
			rl.waiters = append(rl.waiters, func() { wait.Resolve(rt.Void{}) })
			rl.start()
			rt.Await(wait)
		}
	})
}

func abortError(s *rt.AbortSignal) rt.Value {
	e := rt.NewError("The operation was aborted")
	e.Name = "AbortError"
	e.Code = "ABORT_ERR"
	e.Cause = s.Reason
	return e
}
