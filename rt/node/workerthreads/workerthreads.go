package workerthreads

import (
	"scriptgo/rt"
	nodeevents "scriptgo/rt/node/events"
)

// MessagePort is a node:worker_threads message port.
type MessagePort struct {
	*nodeevents.EventEmitter
}

func (p *MessagePort) PostMessage(val rt.Value, transferList ...rt.Value) {}
func (p *MessagePort) Close()                                             {}
func (p *MessagePort) Unref()                                             {}
func (p *MessagePort) Ref()                                               {}

var (
	IsMainThread bool         = true
	ParentPort   *MessagePort = nil
	WorkerData   rt.Value     = rt.Undefined
)

// Worker is a node:worker_threads Worker. A compiled program has no worker
// entry modules to start, so a Worker fails as Node's does when its script
// cannot be loaded: it emits "error" and then "exit" with code 1, after the
// caller has attached its listeners. Code that falls back to doing the work
// itself (Pi's image resizing) then does so instead of waiting forever.
type Worker struct {
	*nodeevents.EventEmitter
}

func NewWorker(filename rt.Value, opts ...rt.Value) *Worker {
	w := &Worker{EventEmitter: nodeevents.NewEventEmitter()}
	name := rt.ToString(filename)
	rt.SetImmediate(func() {
		err := rt.NewError("Cannot start worker " + name + ": worker threads are not supported")
		rt.SetProp(err, "code", "ERR_WORKER_INIT_FAILED")
		if w.ListenerCount("error") > 0 {
			w.Emit("error", err)
		}
		w.Emit("exit", 1.0)
	})
	return w
}

func (w *Worker) PostMessage(val rt.Value, transferList ...rt.Value) {}

func (w *Worker) Terminate() *rt.Promise[float64] {
	return rt.PromiseResolve(0.0)
}

func (w *Worker) Unref() {}
func (w *Worker) Ref()   {}
