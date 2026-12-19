// Package fsread holds the selected typed file-read host operations.
package fsread

import (
	"os"

	"github.com/yukkes/scriptgo/packages/go-runtime/core"
)

// UTF8 reads a file without changing it. A failed operation is reported only
// as a status: the compiler uses this API exclusively when the exception
// payload is discarded by a proven bindingless catch.
func UTF8(path core.Text) (core.Text, bool) {
	data, err := os.ReadFile(path.UTF8())
	if err != nil {
		return "", false
	}
	return core.TextFromUTF8(data), true
}
