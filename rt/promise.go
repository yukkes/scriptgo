package rt

import "reflect"

type promiseState int

const (
	promisePending promiseState = iota
	promiseFulfilled
	promiseRejected
)

// Promise is a JavaScript Promise<T> driven by the cooperative event loop.
type Promise[T any] struct {
	state   promiseState
	val     T
	reason  Value
	handled bool
	waiters []func()
}

// promiseAny is satisfied by every *Promise[T] for dynamic awaiting.
type promiseAny interface {
	awaitAny() Value
	onSettledAny(fn func())
	// settledAny returns the result of a settled promise without awaiting:
	// its value, or (reason, true) when rejected.
	settledAny() (Value, bool)
}

// NewPromise creates a pending Promise.
func NewPromise[T any]() *Promise[T] {
	return &Promise[T]{}
}

// NewPromiseExecutor is `new Promise((resolve, reject) => ...)`.
func NewPromiseExecutor[T any](executor func(resolve func(...Value), reject func(...Value))) *Promise[T] {
	p := NewPromise[T]()
	resolve := func(args ...Value) {
		var v Value = Undefined
		if len(args) > 0 {
			v = args[0]
		}
		if pa, ok := v.(promiseAny); ok {
			pa.onSettledAny(func() {
				res, rejected := pa.settledAny()
				if rejected {
					p.Reject(res)
					return
				}
				p.Resolve(convertTo[T](res))
			})
			return
		}
		p.Resolve(convertTo[T](v))
	}
	func() {
		defer func() {
			if r := recover(); r != nil {
				if t, ok := r.(*Thrown); ok {
					p.Reject(t.Value)
					return
				}
				panic(r)
			}
		}()
		reject := func(args ...Value) {
			var reason Value = Undefined
			if len(args) > 0 {
				reason = args[0]
			}
			p.Reject(reason)
		}
		executor(resolve, reject)
	}()
	return p
}

// Resolve fulfills a pending Promise and schedules waiting reactions as microtasks.
func (p *Promise[T]) Resolve(v T) {
	if p.state != promisePending {
		return
	}
	// If T is Value and v is itself a *Promise, adopt its settlement.
	if pa, ok := any(v).(promiseAny); ok {
		pa.onSettledAny(func() {
			res, rejected := pa.settledAny()
			if rejected {
				p.Reject(res)
				return
			}
			tv, _ := res.(T)
			p.Resolve(tv)
		})
		return
	}
	p.state = promiseFulfilled
	p.val = v
	ws := p.waiters
	p.waiters = nil
	for _, w := range ws {
		QueueMicrotask(w)
	}
}

// Reject rejects a pending Promise and schedules waiting reactions as microtasks.
func (p *Promise[T]) Reject(reason Value) {
	if p.state != promisePending {
		return
	}
	p.state = promiseRejected
	p.reason = reason
	ws := p.waiters
	p.waiters = nil
	if len(ws) == 0 {
		loop.unhandled = append(loop.unhandled, &unhandledEntry{reason: reason, handled: &p.handled})
		return
	}
	p.handled = true
	for _, w := range ws {
		QueueMicrotask(w)
	}
}

func (p *Promise[T]) onSettled(fn func()) {
	if p.state == promisePending {
		p.waiters = append(p.waiters, fn)
		return
	}
	p.handled = true
	QueueMicrotask(fn)
}

func (p *Promise[T]) onSettledAny(fn func()) { p.onSettled(fn) }

// Await suspends the current async goroutine until p settles (always yielding
// at least one microtask turn, as required by ECMA-262) and returns its value
// or throws its rejection reason.
func Await[T any](p *Promise[T]) T {
	if p == nil {
		var zero T
		return zero
	}
	p.handled = true
	wake := make(chan struct{}, 1)
	p.onSettled(func() {
		loop.resumeGoroutine(wake)
	})
	loop.finishTurn()
	<-wake
	if p.state == promiseRejected {
		Throw(p.reason)
	}
	return p.val
}

func (p *Promise[T]) settledAny() (Value, bool) {
	p.handled = true
	if p.state == promiseRejected {
		return p.reason, true
	}
	return p.val, false
}

func (p *Promise[T]) awaitAny() Value {
	return Await(p)
}

// AwaitValue awaits a dynamic value: if it is a Promise it awaits it, otherwise
// it yields one microtask turn and returns the value unchanged.
func AwaitValue(v Value) Value {
	if pa, ok := v.(promiseAny); ok {
		return pa.awaitAny()
	}
	wake := make(chan struct{}, 1)
	QueueMicrotask(func() {
		loop.resumeGoroutine(wake)
	})
	loop.finishTurn()
	<-wake
	return v
}

// Then is Promise.prototype.then.
func Then[T, U any](p *Promise[T], onFulfilled func(T) U, onRejected ...func(Value) U) *Promise[U] {
	p.handled = true
	out := NewPromise[U]()
	p.onSettled(func() {
		defer func() {
			if r := recover(); r != nil {
				if t, ok := r.(*Thrown); ok {
					out.Reject(t.Value)
					return
				}
				panic(r)
			}
		}()
		if p.state == promiseFulfilled {
			if onFulfilled != nil {
				out.Resolve(onFulfilled(p.val))
			} else if v, ok := any(p.val).(U); ok {
				out.Resolve(v)
			} else {
				var zero U
				out.Resolve(zero)
			}
		} else {
			if len(onRejected) > 0 && onRejected[0] != nil {
				out.Resolve(onRejected[0](p.reason))
			} else {
				out.Reject(p.reason)
			}
		}
	})
	return out
}

// ThenPromise is Promise.prototype.then when the callback returns a *Promise[U],
// flattening the nested Promise as JavaScript does.
func ThenPromise[T, U any](p *Promise[T], onFulfilled func(T) *Promise[U], onRejected ...func(Value) *Promise[U]) *Promise[U] {
	p.handled = true
	out := NewPromise[U]()
	adopt := func(inner *Promise[U]) {
		if inner == nil {
			var zero U
			out.Resolve(zero)
			return
		}
		inner.handled = true
		inner.onSettled(func() {
			if inner.state == promiseFulfilled {
				out.Resolve(inner.val)
			} else {
				out.Reject(inner.reason)
			}
		})
	}
	p.onSettled(func() {
		defer func() {
			if r := recover(); r != nil {
				if t, ok := r.(*Thrown); ok {
					out.Reject(t.Value)
					return
				}
				panic(r)
			}
		}()
		if p.state == promiseFulfilled {
			if onFulfilled != nil {
				adopt(onFulfilled(p.val))
			} else if v, ok := any(p.val).(U); ok {
				out.Resolve(v)
			} else {
				var zero U
				out.Resolve(zero)
			}
		} else {
			if len(onRejected) > 0 && onRejected[0] != nil {
				adopt(onRejected[0](p.reason))
			} else {
				out.Reject(p.reason)
			}
		}
	})
	return out
}

// ThenVoid is Promise.prototype.then when the callback returns void.
func ThenVoid[T any](p *Promise[T], onFulfilled func(T), onRejected ...func(Value)) *Promise[Void] {
	p.handled = true
	out := NewPromise[Void]()
	p.onSettled(func() {
		defer func() {
			if r := recover(); r != nil {
				if t, ok := r.(*Thrown); ok {
					out.Reject(t.Value)
					return
				}
				panic(r)
			}
		}()
		if p.state == promiseFulfilled {
			if onFulfilled != nil {
				onFulfilled(p.val)
			}
			out.Resolve(Void{})
		} else {
			if len(onRejected) > 0 && onRejected[0] != nil {
				onRejected[0](p.reason)
				out.Resolve(Void{})
			} else {
				out.Reject(p.reason)
			}
		}
	})
	return out
}

// Catch is Promise.prototype.catch.
func Catch[T any](p *Promise[T], onRejected func(Value) T) *Promise[T] {
	p.handled = true
	out := NewPromise[T]()
	p.onSettled(func() {
		defer func() {
			if r := recover(); r != nil {
				if t, ok := r.(*Thrown); ok {
					out.Reject(t.Value)
					return
				}
				panic(r)
			}
		}()
		if p.state == promiseFulfilled {
			out.Resolve(p.val)
		} else {
			out.Resolve(onRejected(p.reason))
		}
	})
	return out
}

// Finally is Promise.prototype.finally.
func Finally[T any](p *Promise[T], fn func()) *Promise[T] {
	p.handled = true
	out := NewPromise[T]()
	p.onSettled(func() {
		defer func() {
			if r := recover(); r != nil {
				if t, ok := r.(*Thrown); ok {
					out.Reject(t.Value)
					return
				}
				panic(r)
			}
		}()
		fn()
		if p.state == promiseFulfilled {
			out.Resolve(p.val)
		} else {
			out.Reject(p.reason)
		}
	})
	return out
}

// PromiseResolve is Promise.resolve(v).
func PromiseResolve[T any](v T) *Promise[T] {
	p := NewPromise[T]()
	p.Resolve(v)
	return p
}

// PromiseResolveVoid is Promise.resolve().
func PromiseResolveVoid() *Promise[Void] {
	return PromiseResolve(Void{})
}

// PromiseReject is Promise.reject(reason).
func PromiseReject[T any](reason Value) *Promise[T] {
	p := NewPromise[T]()
	p.Reject(reason)
	return p
}

// PromiseAll is Promise.all(promises).
func PromiseAll[T any](ps *Array[*Promise[T]]) *Promise[*Array[T]] {
	out := NewPromise[*Array[T]]()
	n := len(ps.Items)
	if n == 0 {
		out.Resolve(NewArray[T]())
		return out
	}
	results := make([]T, n)
	remaining := n
	for i, p := range ps.Items {
		idx := i
		pr := p
		pr.handled = true
		pr.onSettled(func() {
			if out.state != promisePending {
				return
			}
			if pr.state == promiseRejected {
				out.Reject(pr.reason)
				return
			}
			results[idx] = pr.val
			remaining--
			if remaining == 0 {
				out.Resolve(&Array[T]{Items: results})
			}
		})
	}
	return out
}

// PromiseRace is Promise.race(promises).
func PromiseRace[T any](ps *Array[*Promise[T]]) *Promise[T] {
	out := NewPromise[T]()
	for _, p := range ps.Items {
		pr := p
		pr.handled = true
		pr.onSettled(func() {
			if out.state != promisePending {
				return
			}
			if pr.state == promiseRejected {
				out.Reject(pr.reason)
			} else {
				out.Resolve(pr.val)
			}
		})
	}
	return out
}

// PromiseAllSettled is Promise.allSettled(promises).
func PromiseAllSettled[T any](ps *Array[*Promise[T]]) *Promise[*Array[Value]] {
	out := NewPromise[*Array[Value]]()
	n := len(ps.Items)
	if n == 0 {
		out.Resolve(NewArray[Value]())
		return out
	}
	results := make([]Value, n)
	remaining := n
	for i, p := range ps.Items {
		idx := i
		pr := p
		pr.handled = true
		pr.onSettled(func() {
			if pr.state == promiseFulfilled {
				results[idx] = NewObject("status", "fulfilled", "value", pr.val)
			} else {
				results[idx] = NewObject("status", "rejected", "reason", pr.reason)
			}
			remaining--
			if remaining == 0 {
				out.Resolve(&Array[Value]{Items: results})
			}
		})
	}
	return out
}

type anyPromise interface {
	awaitValue() Value
}

func (p *Promise[T]) awaitValue() Value { return Await(p) }

// AwaitAny awaits any *Promise[T] held as a dynamic Value.
func AwaitAny(p anyPromise) Value { return p.awaitValue() }

// PromiseAllDyn implements Promise.all on heterogeneous/dynamic iterables (e.g. tuples of different Promise types).
func PromiseAllDyn(items Value) *Promise[*Array[Value]] {
	out := NewPromise[*Array[Value]]()
	raw := IterValues(items)
	n := len(raw)
	if n == 0 {
		out.Resolve(NewArray[Value]())
		return out
	}
	results := make([]Value, n)
	remaining := n
	for i, item := range raw {
		idx := i
		if pa, ok := item.(promiseAny); ok && !IsNullish(item) {
			pa.onSettledAny(func() {
				res, rejected := pa.settledAny()
				if out.state != promisePending {
					return
				}
				if rejected {
					out.Reject(res)
					return
				}
				results[idx] = res
				remaining--
				if remaining == 0 {
					out.Resolve(&Array[Value]{Items: results})
				}
			})
		} else {
			results[idx] = item
			remaining--
		}
	}
	if remaining == 0 && out.state == promisePending {
		out.Resolve(&Array[Value]{Items: results})
	}
	return out
}

// PromiseAllSettledDyn implements Promise.allSettled on heterogeneous/dynamic iterables.
func PromiseAllSettledDyn(items Value) *Promise[*Array[Value]] {
	out := NewPromise[*Array[Value]]()
	raw := IterValues(items)
	n := len(raw)
	if n == 0 {
		out.Resolve(NewArray[Value]())
		return out
	}
	results := make([]Value, n)
	remaining := n
	for i, item := range raw {
		idx := i
		if pa, ok := item.(promiseAny); ok && !IsNullish(item) {
			pa.onSettledAny(func() {
				res, rejected := pa.settledAny()
				if rejected {
					results[idx] = NewObject("status", "rejected", "reason", res)
				} else {
					results[idx] = NewObject("status", "fulfilled", "value", res)
				}
				remaining--
				if remaining == 0 {
					out.Resolve(&Array[Value]{Items: results})
				}
			})
		} else {
			results[idx] = NewObject("status", "fulfilled", "value", item)
			remaining--
		}
	}
	if remaining == 0 && out.state == promisePending {
		out.Resolve(&Array[Value]{Items: results})
	}
	return out
}

// PromiseRaceDyn implements Promise.race on heterogeneous/dynamic iterables.
func PromiseRaceDyn(items Value) *Promise[Value] {
	out := NewPromise[Value]()
	for _, item := range IterValues(items) {
		if pa, ok := item.(promiseAny); ok && !IsNullish(item) {
			pa.onSettledAny(func() {
				res, rejected := pa.settledAny()
				if out.state != promisePending {
					return
				}
				if rejected {
					out.Reject(res)
				} else {
					out.Resolve(res)
				}
			})
		} else {
			val := item
			QueueMicrotask(func() {
				if out.state == promisePending {
					out.Resolve(val)
				}
			})
		}
	}
	return out
}

// promiseTarget is implemented by every *Promise[T]; a nil receiver builds a
// new *Promise[T] that settles with src, converting its value with As[T].
type promiseTarget interface {
	adopt(src promiseAny) Value
}

func (*Promise[T]) adopt(src promiseAny) Value {
	p := NewPromise[T]()
	src.onSettledAny(func() {
		res, rejected := src.settledAny()
		if rejected {
			p.Reject(res)
			return
		}
		p.Resolve(As[T](res))
	})
	return p
}

// promiseOf is v as a promise: v itself, or one resolved with v.
func promiseOf(v Value) promiseAny {
	if src, ok := v.(promiseAny); ok {
		return src
	}
	p := NewPromise[Value]()
	p.Resolve(v)
	return p
}

// convertTo converts a dynamic value to T at a typed boundary (as generated
// code would): Opt, numbers, strings and reshaped objects included.
func convertTo[T any](v Value) T {
	if tv, ok := v.(T); ok {
		return tv
	}
	if v == nil {
		var zero T
		return zero
	}
	return toReflect(v, reflect.TypeFor[T]()).Interface().(T)
}

// PromiseResolveVoidOf is Promise.resolve(v) for a Promise<void>: a promise
// argument is followed (it settles when v settles); any other value only
// had to be evaluated.
func PromiseResolveVoidOf(v Value) *Promise[Void] {
	if p, ok := v.(*Promise[Void]); ok {
		return p
	}
	if src, ok := v.(promiseAny); ok {
		return (*Promise[Void])(nil).adopt(src).(*Promise[Void])
	}
	return PromiseResolveVoid()
}

// AdoptValue is what an async function's `return v` resolves with for a
// dynamic v: a promise is awaited, any other value is returned as it is.
func AdoptValue(v Value) Value {
	if _, ok := v.(promiseAny); ok {
		return AwaitValue(v)
	}
	return v
}

// OnSettled calls fn when v, a promise, settles, with its value or
// rejection reason. It reports false (and does not call fn) when v is not a
// promise.
func OnSettled(v Value, fn func(res Value, rejected bool)) bool {
	pa, ok := v.(promiseAny)
	if !ok {
		return false
	}
	pa.onSettledAny(func() { fn(pa.settledAny()) })
	return true
}

// PromiseWithResolvers is Promise.withResolvers(): { promise, resolve, reject }.
func PromiseWithResolvers[T any]() Value {
	var resolve, reject func(...Value)
	p := NewPromiseExecutor[T](func(res func(...Value), rej func(...Value)) { resolve, reject = res, rej })
	return NewObject("promise", p,
		"resolve", func(args ...Value) Value { resolve(args...); return Undefined },
		"reject", func(args ...Value) Value { reject(args...); return Undefined })
}
