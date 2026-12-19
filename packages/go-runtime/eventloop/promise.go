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

func (p *Promise[T]) afterFulfillment(callback func(T)) {
	if p.fulfilled {
		p.queue.Enqueue(func() { callback(p.value) })
	} else {
		p.waiting = append(p.waiting, callback)
	}
}

func (p *Promise[T]) fulfill(value T) {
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
