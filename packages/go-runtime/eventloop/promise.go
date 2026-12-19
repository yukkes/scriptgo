package eventloop

// Promise is the typed fulfillment-only state for proven scalar Promise
// producers. It is owned by a single microtask queue. There is intentionally
// no reject, thenable assimilation, cancellation, or observer API here.
type Promise[T any] struct {
	queue     *Microtasks
	value     T
	fulfilled bool
	waiting   []func(T)
}

func Resolve[T any](queue *Microtasks, value T) *Promise[T] {
	return &Promise[T]{queue: queue, value: value, fulfilled: true}
}

// Pending returns the single-settlement completion of a supported async
// activation. Its continuations use the same queue as Promise.then.
func Pending[T any](queue *Microtasks) (*Promise[T], func(T)) {
	p := &Promise[T]{queue: queue}
	return p, p.fulfill
}

func Await[T any](p *Promise[T], continuation func(T)) { p.afterFulfillment(continuation) }

func (p *Promise[T]) afterFulfillment(callback func(T)) {
	if p.fulfilled {
		p.queue.Enqueue(func() { callback(p.value) })
	} else {
		p.waiting = append(p.waiting, callback)
	}
}

func (p *Promise[T]) fulfill(value T) {
	if p.fulfilled {
		return
	}
	p.fulfilled = true
	p.value = value
	for _, callback := range p.waiting {
		p.afterFulfillment(callback)
	}
	p.waiting = nil
}

func Then[A, B any](parent *Promise[A], callback func(A) B) *Promise[B] {
	child := &Promise[B]{queue: parent.queue}
	parent.afterFulfillment(func(value A) { child.fulfill(callback(value)) })
	return child
}

func ThenVoid[A any](parent *Promise[A], callback func(A)) *Promise[struct{}] {
	return Then(parent, func(value A) struct{} {
		callback(value)
		return struct{}{}
	})
}

func ThenIgnoring[A, B any](parent *Promise[A], callback func() B) *Promise[B] {
	return Then(parent, func(A) B { return callback() })
}

func ThenIgnoringVoid[A any](parent *Promise[A], callback func()) *Promise[struct{}] {
	return ThenIgnoring(parent, func() struct{} {
		callback()
		return struct{}{}
	})
}

// RecoverHandledVoid schedules a nonthrowing catch registered immediately on
// its only rejection producer. When the generated callback can inspect a
// primitive reason, it captures that value directly. No rejected Promise escapes.
func RecoverHandledVoid(queue *Microtasks, callback func()) *Promise[struct{}] {
	p, fulfill := Pending[struct{}](queue)
	queue.Enqueue(func() {
		callback()
		fulfill(struct{}{})
	})
	return p
}

// AllVoid observes fulfillment in one microtask per native input. The
// compiler uses this only when no JavaScript code can observe the values
// array. Rejection, thenable reads, and general iterables are not implied.
func AllVoid(queue *Microtasks, entries ...*Promise[struct{}]) *Promise[struct{}] {
	if len(entries) == 0 {
		return Resolve(queue, struct{}{})
	}
	result, fulfill := Pending[struct{}](queue)
	left := len(entries)
	observe := func(struct{}) {
		left--
		if left == 0 {
			fulfill(struct{}{})
		}
	}
	for _, entry := range entries {
		entry.afterFulfillment(observe)
	}
	return result
}

// AllCollect installs one native fulfillment reaction for each input,
// filling values by input index, not completion order. The frontend only
// calls it for a direct typed literal of promises in this one queue;
// it passes a pure constructor for the single observable result array.
func AllCollect[T, R any](queue *Microtasks, collect func([]T) R, entries ...*Promise[T]) *Promise[R] {
	if len(entries) == 0 {
		return Resolve(queue, collect(nil))
	}
	result, fulfill := Pending[R](queue)
	values := make([]T, len(entries))
	left := len(entries)
	for i, entry := range entries {
		index := i
		entry.afterFulfillment(func(value T) {
			values[index] = value
			left--
			if left == 0 {
				fulfill(collect(values))
			}
		})
	}
	return result
}

// Race installs a reaction per native input; the first observed
// fulfillment settles the result. Subsequent jobs still run but cannot
// overwrite it. The compiler refuses general rejecting or dynamic inputs.
func Race[T any](queue *Microtasks, entries ...*Promise[T]) *Promise[T] {
	result, fulfill := Pending[T](queue)
	for _, entry := range entries {
		entry.afterFulfillment(fulfill)
	}
	return result
}

// New invokes a proven nonthrowing, resolve-only executor synchronously.
// The resolver may escape to this queue and ignores every settlement after
// the first. Rejection and adoption are excluded by the Go emitter.
func New[T any](queue *Microtasks, executor func(func(T))) *Promise[T] {
	result, fulfill := Pending[T](queue)
	executor(fulfill)
	return result
}

// NewVoid maps the JavaScript zero-argument resolver to the internal unit.
func NewVoid(queue *Microtasks, executor func(func())) *Promise[struct{}] {
	return New(queue, func(fulfill func(struct{})) {
		executor(func() { fulfill(struct{}{}) })
	})
}
