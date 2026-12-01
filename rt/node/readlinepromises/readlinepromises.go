package readlinepromises

import (
	"scriptgo/rt"
	nodereadline "scriptgo/rt/node/readline"
)

type Interface = nodereadline.Interface

func CreateInterface(opts ...rt.Value) *Interface {
	return nodereadline.CreateInterface(opts...)
}
