package fsread

import (
	"os"

	"github.com/yukkes/scriptgo/packages/go-runtime/core"
)

// Exists follows links and answers false for filesystem errors. It consumes
// only the typed string lane; URL and byte-path dispatch belong elsewhere.
func Exists(path core.Text) bool {
	_, err := os.Stat(path.UTF8())
	return err == nil
}
