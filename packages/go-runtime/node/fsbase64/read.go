// Package fsbase64 contains the optional typed base64 file encoders.
package fsbase64

import (
	"encoding/base64"
	"os"

	"github.com/yukkes/scriptgo/packages/go-runtime/core"
)

func read(path core.Text, encoding *base64.Encoding) (core.Text, bool) {
	data, err := os.ReadFile(path.UTF8())
	if err != nil {
		return "", false
	}
	return core.TextFromUTF8(encoding.AppendEncode(nil, data)), true
}

func Read(path core.Text) (core.Text, bool)    { return read(path, base64.StdEncoding) }
func ReadURL(path core.Text) (core.Text, bool) { return read(path, base64.RawURLEncoding) }
