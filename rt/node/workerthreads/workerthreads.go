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
