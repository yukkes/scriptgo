// Package readline implements Node.js node:readline line iteration.
package readline

import (
	"bufio"
	"io"
	"os"
	"strings"

	"scriptgo/rt"
)

// Interface reads lines from an io.Reader (defaults to os.Stdin).
type Interface struct {
	r      io.Reader
	closed bool
}

func CreateInterface(opts ...rt.Value) *Interface {
	var r io.Reader = os.Stdin
	if len(opts) > 0 && !rt.IsNullish(opts[0]) {
		if in := rt.GetProp(opts[0], "input"); !rt.IsNullish(in) {
			switch x := in.(type) {
			case string:
				r = strings.NewReader(x)
			case *rt.Bytes:
				r = strings.NewReader(string(x.Data))
			case io.Reader:
				r = x
			}
		}
	}
	return &Interface{r: r}
}

func (rl *Interface) Close() { rl.closed = true }

func (rl *Interface) AsyncIterator() *rt.AsyncGenerator[string] { return rl.Lines() }

// Lines returns an AsyncGenerator yielding each line without blocking the JS loop.
func (rl *Interface) Lines() *rt.AsyncGenerator[string] {
	return rt.NewAsyncGenerator(func(yield func(string)) {
		sc := bufio.NewScanner(rl.r)
		sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
		for !rl.closed {
			line, ok := func() (string, bool) {
				res := rt.Await(rt.Async(func() (rt.Opt[string], error) {
					if sc.Scan() {
						return rt.Some(sc.Text()), nil
					}
					return rt.None[string](), sc.Err()
				}))
				return res.V, res.Ok
			}()
			if !ok {
				break
			}
			yield(line)
		}
	})
}
