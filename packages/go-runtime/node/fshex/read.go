// Package fshex contains the optional typed hex file encoder.
package fshex

import (
	"encoding/hex"
	"os"

	"github.com/yukkes/scriptgo/packages/go-runtime/core"
)

func Read(path core.Text) (core.Text, bool) {
	data, err := os.ReadFile(path.UTF8())
	if err != nil {
		return "", false
	}
	return core.TextFromUTF8(hex.AppendEncode(nil, data)), true
}
