package rt

// Handle is a libuv-style handle for long-lived background sources (file
// watchers, stdin, sockets). While referenced it keeps the event loop alive;
// its goroutines deliver callbacks onto the JS thread with Post.
type Handle struct {
	refd   bool
	closed bool
}

// NewHandle returns a referenced handle. Call only on the JS thread.
func NewHandle() *Handle {
	loop.pendingIO++
	return &Handle{refd: true}
}

// Post schedules fn to run on the JS thread. Safe to call from any goroutine.
func (h *Handle) Post(fn func()) {
	loop.ioDone <- func() {
		if !h.closed {
			fn()
		}
	}
}

// Ref keeps the loop alive while the handle is open.
func (h *Handle) Ref() {
	if !h.refd && !h.closed {
		h.refd = true
		loop.pendingIO++
	}
}

// Unref lets the loop exit even though the handle is open.
func (h *Handle) Unref() {
	if h.refd {
		h.refd = false
		loop.pendingIO--
	}
}

// HasRef reports whether the handle keeps the loop alive.
func (h *Handle) HasRef() bool { return h.refd }

// Close unreferences the handle and drops callbacks posted afterwards.
func (h *Handle) Close() {
	h.Unref()
	h.closed = true
}

// Closed reports whether Close was called.
func (h *Handle) Closed() bool { return h.closed }
