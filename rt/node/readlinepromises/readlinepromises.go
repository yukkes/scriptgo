// Package readlinepromises implements Node.js node:readline/promises.
package readlinepromises

import (
	"scriptgo/rt"
	nodereadline "scriptgo/rt/node/readline"
)

// Interface is the promise-based readline interface.
type Interface struct {
	*nodereadline.Interface
}

func CreateInterface(opts ...rt.Value) *Interface {
	return &Interface{nodereadline.CreateInterface(opts...)}
}

// Question resolves with the next input line.
func (rl *Interface) Question(prompt string, opts ...rt.Value) *rt.Promise[string] {
	return rl.QuestionAsync(prompt, opts...)
}

func (rl *Interface) On(event string, fn rt.Value) *Interface {
	rl.Interface.On(event, fn)
	return rl
}

func (rl *Interface) Off(event string, fn rt.Value) *Interface {
	rl.Interface.Off(event, fn)
	return rl
}
