package rt

import (
	"iter"
	"reflect"
)

type genStop struct{}

type genCmd int

const (
	genCmdNext genCmd = iota
	genCmdClose
	genCmdThrow
)

// GenResult is the { value, done } object returned by Generator.prototype.next().
type GenResult[T any] struct {
	Value  T
	Done   bool
	retVal Value // non-nil when Done carries an explicit return value (e.g. return(v))
}

func firstArg(args []Value) Value {
	if len(args) > 0 && args[0] != nil {
		return args[0]
	}
	return Undefined
}

func returnResult[T any](v Value) *GenResult[T] {
	if v == nil {
		v = Undefined
	}
	return &GenResult[T]{Value: As[T](v), Done: true, retVal: v}
}

// GetValue returns the JS .value property of the result: r.Value when not done,
// the explicit return value if present, or undefined when done without one.
func (r *GenResult[T]) GetValue() Value {
	if r.Done {
		if r.retVal != nil {
			return r.retVal
		}
		return Undefined
	}
	return r.Value
}

// GetField allows dynamic property reads (.value, .done) on IteratorResult.
func (r *GenResult[T]) GetField(name string) (Value, bool) {
	switch name {
	case "value":
		return r.GetValue(), true
	case "done":
		return r.Done, true
	}
	return nil, false
}

// SetField satisfies Fields.
func (r *GenResult[T]) SetField(string, Value) bool { return false }

// InspectFields formats GenResult like Node.
func (r *GenResult[T]) InspectFields() (string, []string, []Value) {
	return "", []string{"value", "done"}, []Value{r.GetValue(), r.Done}
}

// Generator is a JavaScript synchronous Generator<T> run as a coroutine,
// without splitting the generator function into a state machine.
type Generator[T any] struct {
	body    func(yield func(T))
	started bool
	done    bool
	cmd     genCmd
	thrown  Value
	retVal  Value
	hasRet  bool
	// next and stop resume and end the body, run as a coroutine (iter.Pull):
	// each yield switches to the caller and back without the scheduler.
	next func() (T, bool)
	stop func()
	// src, when set, is another iterator this generator stands for (a Map's
	// keys() typed as an IterableIterator): Next pulls from it directly.
	src func() (Value, bool)
}

// setSource makes g stand for the iterator next pulls from.
func (g *Generator[T]) setSource(next func() (Value, bool)) { g.src = next }

// generatorOf is v (an iterator or iterable of another Go type) as a
// *Generator of type target, when target is one.
func generatorOf(v Value, target reflect.Type) (reflect.Value, bool) {
	if target.Kind() != reflect.Pointer {
		return reflect.Value{}, false
	}
	if _, ok := reflect.Zero(target).Interface().(interface{ setSource(func() (Value, bool)) }); !ok {
		return reflect.Value{}, false
	}
	var next func() (Value, bool)
	if it, ok := dynIterOf(v, false); ok {
		next = it.nextDyn
	} else if nx, ok := v.(interface{ nextValue() (Value, bool) }); ok {
		next = nx.nextValue
	} else if _, ok := v.(iterLike); ok {
		vals := IterValues(v)
		i := 0
		next = func() (Value, bool) {
			if i >= len(vals) {
				return nil, false
			}
			i++
			return vals[i-1], true
		}
	} else {
		return reflect.Value{}, false
	}
	g := reflect.New(target.Elem())
	g.Interface().(interface{ setSource(func() (Value, bool)) }).setSource(next)
	return g, true
}

// NewGenerator constructs a lazy synchronous generator.
func NewGenerator[T any](body func(yield func(T))) *Generator[T] {
	return &Generator[T]{body: body}
}

func (g *Generator[T]) start() {
	g.started = true
	g.next, g.stop = iter.Pull(func(yield func(T) bool) {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(genStop); ok {
					// Close or Return ended the body at a yield (its finally blocks ran).
					return
				}
				g.hasRet = false
				g.retVal = nil
				panic(r)
			}
		}()
		g.body(func(v T) {
			if !yield(v) {
				panic(genStop{})
			}
			switch g.cmd {
			case genCmdClose:
				g.cmd = genCmdNext
				panic(genStop{})
			case genCmdThrow:
				g.cmd = genCmdNext
				e := g.thrown
				g.thrown = nil
				Throw(e)
			}
		})
	})
}

func (g *Generator[T]) finishReturn() *GenResult[T] {
	if g.hasRet {
		rv := g.retVal
		g.hasRet = false
		g.retVal = nil
		return returnResult[T](rv)
	}
	return &GenResult[T]{Done: true}
}

// Next advances the generator to the next yield or return.
func (g *Generator[T]) Next() *GenResult[T] {
	if g.done {
		return &GenResult[T]{Done: true}
	}
	if g.src != nil {
		v, ok := g.src()
		if !ok {
			g.done = true
			return &GenResult[T]{Done: true}
		}
		return &GenResult[T]{Value: As[T](v)}
	}
	if !g.started {
		g.start()
	}
	g.cmd = genCmdNext
	// A throw in the body reaches the caller from next: the generator is
	// done then too.
	g.done = true
	v, ok := g.next()
	if !ok {
		return g.finishReturn()
	}
	g.done = false
	return &GenResult[T]{Value: v}
}

// Return terminates a generator with a return value, running active finally blocks.
func (g *Generator[T]) Return(args ...Value) *GenResult[T] {
	rv := firstArg(args)
	if g.done {
		return returnResult[T](rv)
	}
	if !g.started || g.src != nil {
		g.done = true
		return returnResult[T](rv)
	}
	g.cmd = genCmdClose
	g.retVal = rv
	g.hasRet = true
	g.done = true
	v, ok := g.next()
	if !ok {
		return g.finishReturn()
	}
	g.done = false
	return &GenResult[T]{Value: v}
}

// Throw injects an exception at the generator's current yield point.
func (g *Generator[T]) Throw(args ...Value) *GenResult[T] {
	ev := firstArg(args)
	if g.done || !g.started || g.src != nil {
		g.done = true
		Throw(ev)
		return &GenResult[T]{Done: true}
	}
	g.cmd = genCmdThrow
	g.thrown = ev
	g.done = true
	v, ok := g.next()
	if !ok {
		return g.finishReturn()
	}
	g.done = false
	return &GenResult[T]{Value: v}
}

// Close terminates an active generator early, running its finally blocks.
func (g *Generator[T]) Close() {
	if g.done {
		return
	}
	g.done = true
	g.hasRet = false
	g.retVal = nil
	g.thrown = nil
	if !g.started || g.src != nil {
		return
	}
	g.stop()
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
		for _, v := range s.Dense() {
			yield(v)
		}
	default:
		// Any other async or sync iterable (a stream, a generator of another
		// element type, an iterator object).
		g := AsyncIterValues(src)
		defer func() { Await(g.Close()) }()
		for {
			r := Await(g.Next())
			if r.Done {
				return
			}
			yield(As[T](r.Value))
		}
	}
}

// AsyncGenerator is a JavaScript AsyncGenerator<T> driven by the cooperative
// single-token event loop, so it can freely await Promises and run finally
// blocks on early break without data races.
type AsyncGenerator[T any] struct {
	body     func(yield func(T))
	onCancel func(...Value)
	started  bool
	done     bool
	wake     chan struct{}
	cmd      genCmd
	thrown   Value
	retVal   Value
	hasRet   bool
	pending  *Promise[*GenResult[T]]
	// src is the object this is the async iterator of, when an object
	// typed AsyncIterable was converted to its iterator: its other members
	// (a stream's result()) are still the object's.
	src Value
}

type asyncIterable[T any] interface{ AsyncIterator() *AsyncGenerator[T] }

// IterOf is s's async iterator (s[Symbol.asyncIterator]()), remembering s.
func IterOf[T any](s asyncIterable[T]) *AsyncGenerator[T] {
	return IterFrom(s.AsyncIterator(), Value(s))
}

// AsAsyncGenerator unboxes a dynamic Value into *AsyncGenerator[T], adapting
// any asyncIterable[T] via IterOf so the original object stays reachable.
func AsAsyncGenerator[T any](v Value) *AsyncGenerator[T] {
	if v == nil || v == Undefined || v == Null {
		return nil
	}
	if g, ok := v.(*AsyncGenerator[T]); ok {
		return g
	}
	if it, ok := v.(asyncIterable[T]); ok {
		return IterOf[T](it)
	}
	return As[*AsyncGenerator[T]](v)
}

// IterFrom is g, the async iterator of src, remembering src for members
// the iterator does not have.
func IterFrom[T any](g *AsyncGenerator[T], src Value) *AsyncGenerator[T] {
	if g != nil && g.src == nil {
		g.src = src
	}
	return g
}

// SetOnCancel registers a callback invoked when Cancel is called (e.g. closing an HTTP/stream body).
func (g *AsyncGenerator[T]) SetOnCancel(fn func(...Value)) { g.onCancel = fn }

// NewAsyncGenerator constructs a lazy asynchronous generator.
func NewAsyncGenerator[T any](body func(yield func(T))) *AsyncGenerator[T] {
	return &AsyncGenerator[T]{body: body}
}

func (g *AsyncGenerator[T]) finishReturn() *GenResult[T] {
	if g.hasRet {
		rv := g.retVal
		g.hasRet = false
		g.retVal = nil
		return returnResult[T](rv)
	}
	return &GenResult[T]{Done: true}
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
						p.Resolve(g.finishReturn())
					}
					loop.finishTurn()
					return
				}
				g.hasRet = false
				g.retVal = nil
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
				p.Resolve(g.finishReturn())
			}
			loop.finishTurn()
		}()
		<-g.wake
		if g.cmd == genCmdClose {
			return
		}
		yield := func(v T) {
			if g.done {
				panic(genStop{})
			}
			if g.pending != nil {
				p := g.pending
				g.pending = nil
				p.Resolve(&GenResult[T]{Value: v, Done: false})
			}
			loop.finishTurn()
			<-g.wake
			switch g.cmd {
			case genCmdClose:
				g.cmd = genCmdNext
				panic(genStop{})
			case genCmdThrow:
				g.cmd = genCmdNext
				e := g.thrown
				g.thrown = nil
				Throw(e)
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

// Return terminates an async generator with a return value, running active finally blocks.
func (g *AsyncGenerator[T]) Return(args ...Value) *Promise[*GenResult[T]] {
	rv := firstArg(args)
	if g.done {
		return PromiseResolve(returnResult[T](rv))
	}
	if !g.started {
		g.done = true
		return PromiseResolve(returnResult[T](rv))
	}
	if g.pending != nil {
		g.done = true
		g.cmd = genCmdClose
		p := g.pending
		g.pending = nil
		p.Resolve(&GenResult[T]{Done: true})
		return PromiseResolve(returnResult[T](rv))
	}
	p := NewPromise[*GenResult[T]]()
	g.pending = p
	g.cmd = genCmdClose
	g.retVal = rv
	g.hasRet = true
	loop.resumeGoroutine(g.wake)
	return p
}

// Throw injects an exception at the async generator's current yield point.
func (g *AsyncGenerator[T]) Throw(args ...Value) *Promise[*GenResult[T]] {
	ev := firstArg(args)
	if g.done || !g.started {
		g.done = true
		return PromiseReject[*GenResult[T]](ev)
	}
	if g.pending != nil {
		g.done = true
		g.cmd = genCmdClose
		p := g.pending
		g.pending = nil
		p.Resolve(&GenResult[T]{Done: true})
		return PromiseReject[*GenResult[T]](ev)
	}
	p := NewPromise[*GenResult[T]]()
	g.pending = p
	g.cmd = genCmdThrow
	g.thrown = ev
	loop.resumeGoroutine(g.wake)
	return p
}

// Close terminates an active async generator early, running its finally blocks.
func (g *AsyncGenerator[T]) Close() *Promise[*GenResult[T]] {
	if g.done {
		return PromiseResolve(&GenResult[T]{Done: true})
	}
	g.hasRet = false
	g.retVal = nil
	g.thrown = nil
	if !g.started {
		g.done = true
		return PromiseResolve(&GenResult[T]{Done: true})
	}
	if g.pending != nil {
		// A Next() is currently active (the generator goroutine is awaiting
		// inside its body, not parked on g.wake). Resolve the pending read
		// immediately and mark closed so we do not deadlock on g.wake.
		g.done = true
		g.cmd = genCmdClose
		p := g.pending
		g.pending = nil
		p.Resolve(&GenResult[T]{Done: true})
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
	if g.onCancel != nil {
		g.onCancel(reason...)
	}
	return ThenVoid(g.Close(), func(*GenResult[T]) {})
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
		for _, v := range s.Dense() {
			yield(v)
		}
	default:
		// Any other async or sync iterable (a stream, a generator of another
		// element type, an iterator object).
		g := AsyncIterValues(src)
		defer func() { Await(g.Close()) }()
		for {
			r := Await(g.Next())
			if r.Done {
				return
			}
			yield(As[T](r.Value))
		}
	}
}

// DynIter is a generator of any element type seen through rt.Value: every
// *Generator[T] and *AsyncGenerator[T] implements it, and classes with a
// [Symbol.iterator] or [Symbol.asyncIterator] method expose theirs through
// IteratorDyn/AsyncIteratorDyn (emitted next to the method).
type DynIter interface {
	nextDyn() (Value, bool)
	closeDyn()
}

func (g *AsyncGenerator[T]) nextDyn() (Value, bool) {
	r := Await(g.Next())
	if r.Done {
		return nil, false
	}
	return r.Value, true
}

func (g *AsyncGenerator[T]) closeDyn() {
	if g != nil {
		g.CloseIfOpen()
	}
}

// CloseIfOpen ends a for await loop: an iterator left early (break) is
// closed and awaited; a finished one is left alone, as in JS, where return()
// is only called on early exit.
func (g *AsyncGenerator[T]) CloseIfOpen() {
	if !g.done {
		Await(g.Close())
	}
}

// AsyncIterOf returns the iterator for await (const x of v) uses.
func AsyncIterOf(v Value) DynIter {
	if it, ok := dynIterOf(v, true); ok {
		return it
	}
	return AsyncIterValues(v)
}

// IterNext advances an iterator from AsyncIterOf.
func IterNext(it DynIter) (Value, bool) { return it.nextDyn() }

// IterClose ends a for await loop over it (see CloseIfOpen).
func IterClose(it DynIter) { it.closeDyn() }

func (g *Generator[T]) nextDyn() (Value, bool) {
	r := g.Next()
	if r.Done {
		return nil, false
	}
	return r.Value, true
}

func (g *Generator[T]) closeDyn() {
	if g != nil && !g.done {
		g.Close()
	}
}

// dynIterOf returns the iterator of v when v is a generator or a class
// instance with an iterator method; async tells whether async iterators
// count (for await) or only sync ones (for..of).
func dynIterOf(v Value, async bool) (DynIter, bool) {
	if async {
		if it, ok := v.(interface{ AsyncIteratorDyn() DynIter }); ok {
			return it.AsyncIteratorDyn(), true
		}
	}
	if it, ok := v.(interface{ IteratorDyn() DynIter }); ok {
		return it.IteratorDyn(), true
	}
	switch v.(type) {
	case interface{ asyncGen() }:
		if async {
			return v.(DynIter), true
		}
	case DynIter:
		return v.(DynIter), true
	}
	return nil, false
}

func (g *AsyncGenerator[T]) asyncGen() {}

// HasMethod and CallMethod let an async generator (or a web ReadableStream
// it stands for) be used through rt.Value.
func (g *AsyncGenerator[T]) HasMethod(name string) bool {
	switch name {
	case "next", "return", "throw", "getReader", "cancel":
		return true
	}
	return g.src != nil && (HasProp(g.src, name) || TypeOf(GetProp(g.src, name)) == "function")
}

func (g *AsyncGenerator[T]) CallMethod(name string, args ...Value) (Value, bool) {
	switch name {
	case "next":
		return g.Next(), true
	case "return":
		return g.Return(args...), true
	case "throw":
		return g.Throw(args...), true
	case "getReader":
		return g.GetReader(), true
	case "cancel":
		return g.Cancel(args...), true
	}
	if g.src != nil && g.HasMethod(name) {
		return CallMethod(g.src, name, args...), true
	}
	return nil, false
}

func (r *StreamReader[T]) HasMethod(name string) bool {
	switch name {
	case "read", "cancel", "releaseLock":
		return true
	}
	return false
}

func (r *StreamReader[T]) CallMethod(name string, args ...Value) (Value, bool) {
	switch name {
	case "read":
		return r.Read(), true
	case "cancel":
		return r.Cancel(args...), true
	case "releaseLock":
		r.ReleaseLock()
		return Undefined, true
	}
	return nil, false
}

// IterGenerator is v[Symbol.iterator]() on a built-in iterable (an array, a
// string, Intl segments, a Map or Set, an iterator): a generator of its
// elements, converted to T.
func IterGenerator[T any](v Value) *Generator[T] {
	if g, ok := v.(*Generator[T]); ok {
		return g
	}
	return NewGenerator(func(yield func(T)) {
		if it, ok := dynIterOf(v, false); ok {
			defer it.closeDyn()
			for {
				x, ok := it.nextDyn()
				if !ok {
					return
				}
				yield(As[T](x))
			}
		}
		for _, x := range IterValues(v) {
			yield(As[T](x))
		}
	})
}

func (g *Generator[T]) HasMethod(name string) bool {
	switch name {
	case "next", "return", "throw":
		return true
	}
	return false
}

func (g *Generator[T]) CallMethod(name string, args ...Value) (Value, bool) {
	switch name {
	case "next":
		return g.Next(), true
	case "return":
		return g.Return(args...), true
	case "throw":
		return g.Throw(args...), true
	}
	return nil, false
}

// CloseOnThrow, deferred by a for-of loop over an iterator, closes the
// iterator when the loop body throws, as JS calls its return() then; the
// exception goes on (one the close throws is dropped, as in JS). The loop
// sets *it to nil once it is past the loop.
func CloseOnThrow[I DynIter](it *I) {
	r := recover()
	if r == nil {
		return
	}
	if any(*it) != nil {
		func() {
			defer func() { _ = recover() }()
			(*it).closeDyn()
		}()
	}
	panic(r)
}
