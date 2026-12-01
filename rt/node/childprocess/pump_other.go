//go:build !linux

package childprocess

import (
	"os"
	"sync"

	nodestream "scriptgo/rt/node/stream"
)

// pumpAll reads each output pipe on its own goroutine.
func pumpAll(files []*os.File, streams []*nodestream.Readable, wg *sync.WaitGroup) {
	pumpEach(files, streams, wg)
}
