// Package stream implements core Node.js node:stream helpers (PassThrough,
// Readable.from, async iteration over chunks).
package stream

import (
	"scriptgo/rt"
	"scriptgo/rt/node/events"
)

// PassThrough is a minimal bidirectional stream backed by EventEmitter.
type PassThrough struct {
	*events.EventEmitter
	chunks []rt.Value
	ended  bool
}

func NewPassThrough() *PassThrough {
	return &PassThrough{EventEmitter: events.NewEventEmitter()}
}

func (p *PassThrough) Write(chunk rt.Value) bool {
	p.chunks = append(p.chunks, chunk)
	p.Emit("data", chunk)
	return true
}

func (p *PassThrough) End(chunk ...rt.Value) {
	if len(chunk) > 0 && !rt.IsUndefined(chunk[0]) {
		p.Write(chunk[0])
	}
	p.ended = true
	p.Emit("end")
	p.Emit("finish")
}

// Chunks returns all written chunks as an AsyncGenerator for `for await`.
func (p *PassThrough) Chunks() *rt.AsyncGenerator[rt.Value] {
	return rt.NewAsyncGenerator(func(yield func(rt.Value)) {
		for _, c := range p.chunks {
			yield(c)
		}
	})
}

// ReadableFrom wraps an Array into an AsyncGenerator.
func ReadableFrom[T any](items *rt.Array[T]) *rt.AsyncGenerator[T] {
	return rt.NewAsyncGenerator(func(yield func(T)) {
		for _, it := range items.Items {
			yield(it)
		}
	})
}
