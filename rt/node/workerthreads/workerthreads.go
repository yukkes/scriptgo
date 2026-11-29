package workerthreads

import (
	"scriptgo/rt"
	nodeevents "scriptgo/rt/node/events"
)

var (
	IsMainThread bool     = true
	ParentPort   rt.Value = rt.Null
	WorkerData   rt.Value = rt.Undefined
)

// Worker is a minimal node:worker_threads Worker stub.
type Worker struct {
	*nodeevents.EventEmitter
}

func NewWorker(filename rt.Value, opts ...rt.Value) *Worker {
	return &Worker{EventEmitter: nodeevents.NewEventEmitter()}
}

func (w *Worker) PostMessage(val rt.Value, transferList ...rt.Value) {}

func (w *Worker) Terminate() *rt.Promise[float64] {
	return rt.PromiseResolve(0.0)
}

func (w *Worker) Unref() {}
func (w *Worker) Ref()   {}
