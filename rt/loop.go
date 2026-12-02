package rt

import (
	"fmt"
	"runtime/debug"
	"sort"
	"time"
)

// Void is the Go value type for Promise<void>.
type Void = struct{}

type timerEntry struct {
	id       float64
	due      time.Time
	fn       func()
	canceled bool
	delay    time.Duration
	fake     bool   // on the fake clock (faketimers.go)
	stack    string // creation stack, kept only with SCRIPTGO_TRACE
}

type immEntry struct {
	id       float64
	fn       func()
	canceled bool
}

type eventLoop struct {
	doneStack  []chan struct{}
	microtasks []func()
	immediates []*immEntry
	timers     []*timerEntry
	nextID     float64
	pendingIO  int
	ioDone     chan func()
	// unref holds timer ids that do not keep the loop alive (timer.unref()).
	unref map[float64]bool
	// handles counts other live handles that keep the loop alive (a stdin
	// reader, a server), like libuv's referenced handles.
	handles   int
	unhandled []*unhandledEntry
}

type unhandledEntry struct {
	reason  Value
	handled *bool
}

var loop = &eventLoop{
	ioDone: make(chan func(), 256),
}

// pushTurn pushes a completion channel onto the cooperative turn stack.
func (l *eventLoop) pushTurn() chan struct{} {
	ch := make(chan struct{})
	l.doneStack = append(l.doneStack, ch)
	return ch
}

// finishTurn pops and closes the current turn's completion channel, handing
// execution back to the caller or event loop.
func (l *eventLoop) finishTurn() {
	n := len(l.doneStack)
	if n == 0 {
		return
	}
	ch := l.doneStack[n-1]
	l.doneStack = l.doneStack[:n-1]
	close(ch)
}

// resumeGoroutine hands the single JS execution token to a suspended goroutine
// and waits until it either suspends again or completes.
func (l *eventLoop) resumeGoroutine(wake chan struct{}) {
	done := l.pushTurn()
	wake <- struct{}{}
	<-done
}

// QueueMicrotask is the global queueMicrotask(fn).
func QueueMicrotask(fn func()) {
	loop.microtasks = append(loop.microtasks, fn)
}

// SetTimeout is setTimeout(fn, delayMs).
func SetTimeout(fn func(), delayMs ...float64) float64 {
	ms := 0.0
	if len(delayMs) > 0 && delayMs[0] > 0 {
		ms = delayMs[0]
	}
	loop.nextID++
	id := loop.nextID
	d := time.Duration(ms * float64(time.Millisecond))
	t := &timerEntry{id: id, fn: fn, delay: d}
	if traceThrows {
		t.stack = string(debug.Stack())
	}
	addTimer(t, d, "setTimeout")
	return id
}

// ClearTimeout is clearTimeout(id).
func ClearTimeout(id float64) {
	for _, t := range fake.timers {
		if t.id == id {
			t.canceled = true
		}
	}
	for _, t := range loop.timers {
		if t.id == id {
			t.canceled = true
		}
	}
}

// SetInterval is setInterval(fn, delayMs).
func SetInterval(fn func(), delayMs ...float64) float64 {
	ms := 1.0
	if len(delayMs) > 0 && delayMs[0] > 0 {
		ms = delayMs[0]
	}
	loop.nextID++
	id := loop.nextID
	var schedule func()
	var entry *timerEntry
	schedule = func() {
		entry = &timerEntry{
			id: id,
			fn: func() {
				fn()
				if !entry.canceled {
					schedule()
				}
			},
		}
		addTimer(entry, time.Duration(ms*float64(time.Millisecond)), "setInterval")
	}
	schedule()
	return id
}

// ClearInterval is clearInterval(id).
func ClearInterval(id float64) { ClearTimeout(id) }

// SetImmediate is setImmediate(fn).
func SetImmediate(fn func()) float64 {
	loop.nextID++
	id := loop.nextID
	loop.immediates = append(loop.immediates, &immEntry{id: id, fn: fn})
	return id
}

// ClearImmediate is clearImmediate(id).
func ClearImmediate(id float64) {
	for _, im := range loop.immediates {
		if im.id == id {
			im.canceled = true
		}
	}
}

// OnUncaughtException, when set, receives what a timer, immediate or I/O
// callback throws instead of the process ending (a test runner fails the
// running test and goes on, as vitest does).
var OnUncaughtException func(err Value)

// task runs one event loop callback.
func (l *eventLoop) task(fn func()) {
	if OnUncaughtException == nil {
		fn()
		return
	}
	defer func() {
		if r := recover(); r != nil {
			th, ok := AsThrown(r)
			if !ok {
				panic(r)
			}
			OnUncaughtException(th.Value)
		}
	}()
	fn()
}

// OnUnhandledRejection, when set, receives unhandled rejections instead of
// the process exiting (a test runner reports them and goes on).
var OnUnhandledRejection func(reason Value)

func (l *eventLoop) drainMicrotasks() {
	for len(l.microtasks) > 0 {
		fn := l.microtasks[0]
		l.microtasks = l.microtasks[1:]
		fn()
	}
	if len(l.unhandled) > 0 {
		pending := l.unhandled
		l.unhandled = nil
		for _, u := range pending {
			if !*u.handled {
				if OnUnhandledRejection != nil {
					OnUnhandledRejection(u.reason)
					continue
				}
				ErrorLog("UnhandledPromiseRejection:", Inspect(u.reason))
				Exit(1)
			}
		}
	}
}

func (l *eventLoop) compactTimers() {
	out := l.timers[:0]
	for _, t := range l.timers {
		if !t.canceled {
			out = append(out, t)
		}
	}
	l.timers = out
}

// Drain runs the cooperative event loop until all microtasks, timers, and
// pending background I/O operations complete.
func Drain() { loop.drain(nil) }

// DrainUntil runs the event loop like Drain but returns as soon as done
// reports true, leaving what still keeps the loop alive (a test runner
// moving on from a file whose server was never closed).
func DrainUntil(done func() bool) { loop.drain(done) }

func (l *eventLoop) drain(done func() bool) {
	for {
		l.drainMicrotasks()
		if done != nil && done() {
			return
		}

		if len(l.immediates) > 0 {
			im := l.immediates[0]
			l.immediates = l.immediates[1:]
			if !im.canceled {
				l.task(im.fn)
			}
			continue
		}

		l.compactTimers()
		if len(l.timers) > 0 {
			sort.SliceStable(l.timers, func(i, j int) bool {
				if l.timers[i].due.Equal(l.timers[j].due) {
					return l.timers[i].id < l.timers[j].id
				}
				return l.timers[i].due.Before(l.timers[j].due)
			})
			now := time.Now()
			if !l.timers[0].due.After(now) {
				t := l.timers[0]
				l.timers = l.timers[1:]
				if !t.canceled {
					l.task(t.fn)
				}
				// I/O completed meanwhile runs before the next timer, as
				// Node polls between its timer phases: a chain of
				// setTimeout(0) does not starve it.
				l.drainMicrotasks()
				select {
				case cb := <-l.ioDone:
					l.task(cb)
				default:
				}
				continue
			}
		}

		// Non-blocking check for any completed background I/O.
		select {
		case cb := <-l.ioDone:
			l.task(cb)
			continue
		default:
		}

		if l.refTimers() == 0 && l.pendingIO == 0 && l.handles == 0 {
			return
		}

		if traceThrows {
			l.traceWait()
		}
		if len(l.timers) > 0 {
			wait := time.Until(l.timers[0].due)
			if wait < 0 {
				wait = 0
			}
			timer := time.NewTimer(wait)
			select {
			case cb := <-l.ioDone:
				timer.Stop()
				l.task(cb)
			case <-timer.C:
			}
		} else {
			cb := <-l.ioDone
			l.task(cb)
		}
	}
}

// traceWait reports what keeps the loop alive when it is about to block for
// a while (SCRIPTGO_TRACE=1): referenced timers due in over a second, with
// the stacks that created them, pending I/O and live handles.
func (l *eventLoop) traceWait() {
	for _, t := range l.timers {
		if !t.canceled && !l.unref[t.id] && time.Until(t.due) > time.Second {
			ErrorLog(fmt.Sprintf("scriptgo: loop waits on timer %v due in %v (pendingIO=%d handles=%d)\n%s", t.id, time.Until(t.due).Round(time.Millisecond), l.pendingIO, l.handles, t.stack))
		}
	}
	if len(l.timers) == 0 {
		ErrorLog(fmt.Sprintf("scriptgo: loop waits on I/O (pendingIO=%d handles=%d)", l.pendingIO, l.handles))
	}
}

func (l *eventLoop) refTimers() int {
	n := 0
	for _, t := range l.timers {
		if !t.canceled && !l.unref[t.id] {
			n++
		}
	}
	return n
}

// UnrefTimer makes a timer not keep the event loop alive (timeout.unref()).
func UnrefTimer(id float64) {
	if loop.unref == nil {
		loop.unref = map[float64]bool{}
	}
	loop.unref[id] = true
}

// RefreshTimer restarts a pending timeout's delay from now
// (timeout.refresh()).
func RefreshTimer(id float64) {
	for _, t := range loop.timers {
		if t.id == id && !t.canceled {
			t.due = time.Now().Add(t.delay)
		}
	}
	for _, t := range fake.timers {
		if t.id == id && !t.canceled {
			t.due = fake.now.Add(t.delay)
		}
	}
}

// RefTimer undoes UnrefTimer (timeout.ref()).
func RefTimer(id float64) { delete(loop.unref, id) }

// RefHandle and UnrefHandle count a live handle (such as a stream being
// read) that keeps the event loop running until it is closed.
func RefHandle()   { loop.handles++ }
func UnrefHandle() { loop.handles-- }

// Post schedules fn on the JS thread from any goroutine (an I/O completion
// that is not tied to a pending Async call, such as data read from stdin).
func Post(fn func()) { loop.ioDone <- fn }

// RunAsync executes an async function body cooperatively on a goroutine,
// running synchronously up to its first await before returning its Promise.
func RunAsync[T any](body func() T) *Promise[T] {
	p := NewPromise[T]()
	done := loop.pushTurn()
	go func() {
		defer func() {
			if r := recover(); r != nil {
				if t, ok := AsThrown(r); ok {
					p.Reject(t.Value)
					loop.finishTurn()
					return
				}
				loop.finishTurn()
				panic(r)
			}
			loop.finishTurn()
		}()
		v := body()
		p.Resolve(v)
	}()
	<-done
	return p
}

// RunAsyncVoid executes an async void function body cooperatively.
func RunAsyncVoid(body func()) *Promise[Void] {
	return RunAsync(func() Void {
		body()
		return Void{}
	})
}

// Async runs a blocking Go function off the JS thread in parallel and settles
// the returned Promise back on the cooperative event loop.
func Async[T any](fn func() (T, error)) *Promise[T] {
	p := NewPromise[T]()
	loop.pendingIO++
	go func() {
		v, err := fn()
		loop.ioDone <- func() {
			loop.pendingIO--
			if err != nil {
				if th, ok := err.(*Thrown); ok {
					p.Reject(th.Value)
				} else {
					p.Reject(ErrorFromGo(err))
				}
			} else {
				p.Resolve(v)
			}
		}
	}()
	return p
}

// AsyncVoid runs a blocking Go function returning only an error off the JS thread.
func AsyncVoid(fn func() error) *Promise[Void] {
	return Async(func() (Void, error) {
		return Void{}, fn()
	})
}
