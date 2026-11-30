package rt

type genStop struct{}

type genCmd int

const (
	genCmdNext genCmd = iota
	genCmdClose
)

// GenResult is the { value, done } object returned by Generator.prototype.next().
type GenResult[T any] struct {
	Value T
	Done  bool
}

// GetField allows dynamic property reads (.value, .done) on IteratorResult.
func (r *GenResult[T]) GetField(name string) (Value, bool) {
	switch name {
	case "value":
		if r.Done {
			return Undefined, true
		}
		return r.Value, true
	case "done":
		return r.Done, true
	}
	return nil, false
}

// SetField satisfies Fields.
func (r *GenResult[T]) SetField(string, Value) bool { return false }

// InspectFields formats GenResult like Node.
func (r *GenResult[T]) InspectFields() (string, []string, []Value) {
	var v Value = r.Value
	if r.Done {
		v = Undefined
	}
	return "", []string{"value", "done"}, []Value{v, r.Done}
}

// Generator is a JavaScript synchronous Generator<T> run cooperatively on a
// goroutine without splitting the generator function into a state machine.
type Generator[T any] struct {
	body    func(yield func(T))
	started bool
	done    bool
	cmd     chan genCmd
	res     chan genEvent[T]
}

type genEvent[T any] struct {
	val    T
	done   bool
	thrown *Thrown
}

// NewGenerator constructs a lazy synchronous generator.
func NewGenerator[T any](body func(yield func(T))) *Generator[T] {
	return &Generator[T]{body: body}
}

func (g *Generator[T]) start() {
	g.started = true
	g.cmd = make(chan genCmd)
	g.res = make(chan genEvent[T])
	go func() {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(genStop); ok {
					g.res <- genEvent[T]{done: true}
					return
				}
				if t, ok := r.(*Thrown); ok {
					g.res <- genEvent[T]{done: true, thrown: t}
					return
				}
				panic(r)
			}
			g.res <- genEvent[T]{done: true}
		}()
		c := <-g.cmd
		if c == genCmdClose {
			return
		}
		yield := func(v T) {
			g.res <- genEvent[T]{val: v}
			next := <-g.cmd
			if next == genCmdClose {
				panic(genStop{})
			}
		}
		g.body(yield)
	}()
}

// Next advances the generator to the next yield or return.
func (g *Generator[T]) Next() *GenResult[T] {
	if g.done {
		return &GenResult[T]{Done: true}
	}
	if !g.started {
		g.start()
	}
	g.cmd <- genCmdNext
	ev := <-g.res
	if ev.done {
		g.done = true
	}
	if ev.thrown != nil {
		panic(ev.thrown)
	}
	return &GenResult[T]{Value: ev.val, Done: ev.done}
}

// Close terminates an active generator early, running its finally blocks.
func (g *Generator[T]) Close() {
	if g.done {
		return
	}
	g.done = true
	if !g.started {
		return
	}
	g.cmd <- genCmdClose
	ev := <-g.res
	if ev.thrown != nil {
		panic(ev.thrown)
	}
}

// ToArray drains the generator into a *Array[T] (for spread and Array.from).
func (g *Generator[T]) ToArray() *Array[T] {
	out := []T{}
	for {
		r := g.Next()
		if r.Done {
			break
		}
		out = append(out, r.Value)
	}
	return &Array[T]{Items: out}
}

func (g *Generator[T]) iterValuesDyn() []Value {
	return ToValues(g.ToArray().Items)
}

// YieldAll implements `yield*` for a Generator or Array inside a sync generator.
func YieldAll[T any](yield func(T), src any) {
	switch s := src.(type) {
	case *Generator[T]:
		defer s.Close()
		for {
			r := s.Next()
			if r.Done {
				return
			}
			yield(r.Value)
		}
	case *Array[T]:
		for _, v := range s.Items {
			yield(v)
		}
	}
}

// AsyncGenerator is a JavaScript AsyncGenerator<T> driven by the cooperative
// single-token event loop, so it can freely await Promises and run finally
// blocks on early break without data races.
type AsyncGenerator[T any] struct {
	body    func(yield func(T))
	started bool
	done    bool
	wake    chan struct{}
	cmd     genCmd
	pending *Promise[*GenResult[T]]
}

// NewAsyncGenerator constructs a lazy asynchronous generator.
func NewAsyncGenerator[T any](body func(yield func(T))) *AsyncGenerator[T] {
	return &AsyncGenerator[T]{body: body}
}

func (g *AsyncGenerator[T]) start() {
	g.started = true
	g.wake = make(chan struct{}, 1)
	go func() {
		defer func() {
			g.done = true
			if r := recover(); r != nil {
				if _, ok := r.(genStop); ok {
					if g.pending != nil {
						p := g.pending
						g.pending = nil
						p.Resolve(&GenResult[T]{Done: true})
					}
					loop.finishTurn()
					return
				}
				if t, ok := r.(*Thrown); ok {
					if g.pending != nil {
						p := g.pending
						g.pending = nil
						p.Reject(t.Value)
					}
					loop.finishTurn()
					return
				}
				loop.finishTurn()
				panic(r)
			}
			if g.pending != nil {
				p := g.pending
				g.pending = nil
				p.Resolve(&GenResult[T]{Done: true})
			}
			loop.finishTurn()
		}()
		<-g.wake
		if g.cmd == genCmdClose {
			return
		}
		yield := func(v T) {
			if g.pending != nil {
				p := g.pending
				g.pending = nil
				p.Resolve(&GenResult[T]{Value: v, Done: false})
			}
			loop.finishTurn()
			<-g.wake
			if g.cmd == genCmdClose {
				panic(genStop{})
			}
		}
		g.body(yield)
	}()
}

// Next requests the next yielded item as a Promise.
func (g *AsyncGenerator[T]) Next() *Promise[*GenResult[T]] {
	if g.done {
		return PromiseResolve(&GenResult[T]{Done: true})
	}
	if !g.started {
		g.start()
	}
	p := NewPromise[*GenResult[T]]()
	g.pending = p
	g.cmd = genCmdNext
	loop.resumeGoroutine(g.wake)
	return p
}

// Close terminates an active async generator early, running its finally blocks.
func (g *AsyncGenerator[T]) Close() *Promise[*GenResult[T]] {
	if g.done {
		return PromiseResolve(&GenResult[T]{Done: true})
	}
	if !g.started {
		g.done = true
		return PromiseResolve(&GenResult[T]{Done: true})
	}
	p := NewPromise[*GenResult[T]]()
	g.pending = p
	g.cmd = genCmdClose
	loop.resumeGoroutine(g.wake)
	return p
}

// Cancel closes the async generator (ReadableStream.prototype.cancel compatibility).
func (g *AsyncGenerator[T]) Cancel(reason ...Value) *Promise[Void] {
	return RunAsyncVoid(func() {
		Await(g.Close())
	})
}

// StreamReader adapts an AsyncGenerator to the Web Streams ReadableStreamDefaultReader API.
type StreamReader[T any] struct {
	gen *AsyncGenerator[T]
}

// GetReader returns a Web Streams-compatible reader over this async generator.
func (g *AsyncGenerator[T]) GetReader() *StreamReader[T] {
	return &StreamReader[T]{gen: g}
}

func (r *StreamReader[T]) Read() *Promise[*GenResult[T]] { return r.gen.Next() }
func (r *StreamReader[T]) Cancel(reason ...Value) *Promise[Void] {
	return r.gen.Cancel(reason...)
}
func (r *StreamReader[T]) ReleaseLock() {}

// AsyncYieldAll implements `yield*` inside an async generator for another
// AsyncGenerator, a sync Generator, or an Array.
func AsyncYieldAll[T any](yield func(T), src any) {
	switch s := src.(type) {
	case *AsyncGenerator[T]:
		defer func() { Await(s.Close()) }()
		for {
			r := Await(s.Next())
			if r.Done {
				return
			}
			yield(r.Value)
		}
	case *Generator[T]:
		defer s.Close()
		for {
			r := s.Next()
			if r.Done {
				return
			}
			yield(r.Value)
		}
	case *Array[T]:
		for _, v := range s.Items {
			yield(v)
		}
	default:
		// Streams and other async iterables of any element type.
		if it := asAnyAsyncIter(src); it != nil {
			for {
				v, ok := it.nextAny()
				if !ok {
					return
				}
				yield(As[T](v))
			}
		}
	}
}

// adoptAsyncIterable makes the zero AsyncGenerator g yield src's values,
// converted to T. It lets rt.As view any async iterable (a class with
// [Symbol.asyncIterator]) as the AsyncGenerator a typed slot expects.
func (g *AsyncGenerator[T]) adoptAsyncIterable(src anyAsyncIter) {
	g.body = func(yield func(T)) {
		for {
			v, ok := src.nextAny()
			if !ok {
				return
			}
			yield(As[T](v))
		}
	}
}

type asyncAdopter interface{ adoptAsyncIterable(anyAsyncIter) }
