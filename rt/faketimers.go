package rt

import (
	"sort"
	"time"
)

// Fake timers (vitest's vi.useFakeTimers): while installed, setTimeout and
// setInterval add timers to a virtual clock that only advances when the
// test says so, and Date reads that clock. The event loop never fires them.
type fakeClock struct {
	active bool
	now    time.Time
	timers []*timerEntry
	// date, when set without fake timers (vi.setSystemTime), is what Date
	// reads.
	date *time.Time
	// apis are the faked APIs (node:test mock.timers.enable({apis})); nil
	// is all of them.
	apis map[string]bool
}

func (f *fakeClock) fakes(api string) bool { return f.active && (f.apis == nil || f.apis[api]) }

var fake fakeClock

// nowTime is the current time as Date sees it.
func nowTime() time.Time {
	if fake.fakes("Date") {
		return fake.now
	}
	if fake.date != nil {
		return *fake.date
	}
	return time.Now()
}

// addTimer schedules t, on the fake clock when fake timers are installed.
func addTimer(t *timerEntry, d time.Duration, api string) {
	if fake.fakes(api) {
		t.due = fake.now.Add(d)
		t.fake = true
		fake.timers = append(fake.timers, t)
		return
	}
	t.due = time.Now().Add(d)
	loop.timers = append(loop.timers, t)
}

// FakeTimersInstall is vi.useFakeTimers().
func FakeTimersInstall() {
	if fake.active {
		return
	}
	now := nowTime()
	fake.active = true
	fake.now = now
	fake.timers = nil
}

// FakeTimersInstallAPIs is node:test's mock.timers.enable({apis, now}):
// only the listed APIs (setTimeout, setInterval, Date) are faked, and the
// clock starts at now (default 0).
func FakeTimersInstallAPIs(apis []string, now float64) {
	FakeTimersUninstall()
	fake.active = true
	fake.now = time.UnixMilli(int64(now))
	if len(apis) > 0 {
		fake.apis = map[string]bool{}
		for _, a := range apis {
			fake.apis[a] = true
		}
	}
}

// FakeTimersUninstall is vi.useRealTimers(): pending fake timers are
// dropped, Date reads the real clock again.
func FakeTimersUninstall() {
	fake = fakeClock{}
}

// FakeTimersActive is vi.isFakeTimers().
func FakeTimersActive() bool { return fake.active }

// FakeSetSystemTime is vi.setSystemTime(ms).
func FakeSetSystemTime(ms float64) {
	t := time.UnixMilli(int64(ms))
	if fake.active {
		// Moves the clock without firing timers (their due times shift
		// with it, as @sinonjs/fake-timers' setSystemTime does).
		delta := t.Sub(fake.now)
		for _, x := range fake.timers {
			x.due = x.due.Add(delta)
		}
		fake.now = t
		return
	}
	fake.date = &t
}

// FakeTimerCount is vi.getTimerCount().
func FakeTimerCount() float64 {
	n := 0
	for _, t := range fake.timers {
		if !t.canceled {
			n++
		}
	}
	return float64(n)
}

// FakeClearAll is vi.clearAllTimers().
func FakeClearAll() { fake.timers = nil }

// fakeNext removes and returns the earliest pending fake timer due at or
// before limit (any when limit is zero).
func fakeNext(limit time.Time) *timerEntry {
	out := fake.timers[:0]
	for _, t := range fake.timers {
		if !t.canceled {
			out = append(out, t)
		}
	}
	fake.timers = out
	if len(out) == 0 {
		return nil
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].due.Equal(out[j].due) {
			return out[i].id < out[j].id
		}
		return out[i].due.Before(out[j].due)
	})
	t := out[0]
	if !limit.IsZero() && t.due.After(limit) {
		return nil
	}
	fake.timers = out[1:]
	return t
}

func fakeFire(t *timerEntry) {
	if t.due.After(fake.now) {
		fake.now = t.due
	}
	t.fn()
}

// flushAsync lets promise callbacks run between fake timers (the async
// variants), as @sinonjs/fake-timers does with a real setTimeout(0).
func flushAsync() {
	p := NewPromise[Void]()
	t := &timerEntry{fn: func() { p.Resolve(Void{}) }}
	loop.nextID++
	t.id = loop.nextID
	t.due = time.Now()
	loop.timers = append(loop.timers, t)
	Await(p)
}

// FakeAdvance is vi.advanceTimersByTime(ms) and its async variant.
func FakeAdvance(ms float64, async bool) {
	if !fake.active {
		return
	}
	end := fake.now.Add(time.Duration(ms * float64(time.Millisecond)))
	if async {
		// tickAsync lets pending promise callbacks run before the first
		// timer, so work they schedule falls in this tick.
		flushAsync()
	}
	for fake.active {
		t := fakeNext(end)
		if t == nil {
			break
		}
		fakeFire(t)
		if async {
			flushAsync()
		}
	}
	if fake.active && end.After(fake.now) {
		fake.now = end
	}
}

// FakeRunAll is vi.runAllTimers() (with a loop limit, as sinon's).
func FakeRunAll(async bool) {
	for i := 0; fake.active && i < 10000; i++ {
		if async {
			flushAsync()
		}
		t := fakeNext(time.Time{})
		if t == nil {
			return
		}
		fakeFire(t)
	}
}

// FakeRunPending is vi.runOnlyPendingTimers(): the timers pending now,
// not those they schedule.
func FakeRunPending(async bool) {
	if !fake.active {
		return
	}
	var last time.Time
	for _, t := range fake.timers {
		if !t.canceled && t.due.After(last) {
			last = t.due
		}
	}
	if async {
		flushAsync()
	}
	pending := map[*timerEntry]bool{}
	for _, t := range fake.timers {
		pending[t] = true
	}
	for fake.active {
		t := fakeNext(last)
		if t == nil {
			return
		}
		if !pending[t] {
			continue
		}
		fakeFire(t)
		if async {
			flushAsync()
		}
	}
}

// FakeNextTimer is vi.advanceTimersToNextTimer().
func FakeNextTimer(async bool) {
	if !fake.active {
		return
	}
	if async {
		flushAsync()
	}
	if t := fakeNext(time.Time{}); t != nil {
		fakeFire(t)
		if async {
			flushAsync()
		}
	}
}

// SetRealTimeout is setTimeout on the real clock even while fake timers
// are installed (the test runner's own timeouts and polling).
func SetRealTimeout(fn func(), ms float64) float64 {
	loop.nextID++
	t := &timerEntry{id: loop.nextID, fn: fn, delay: time.Duration(ms * float64(time.Millisecond))}
	t.due = time.Now().Add(t.delay)
	loop.timers = append(loop.timers, t)
	return t.id
}

// RealNow is the real clock (vi.getRealSystemTime).
func RealNow() float64 { return float64(time.Now().UnixMilli()) }
