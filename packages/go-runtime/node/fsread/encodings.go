package fsread

import (
	"os"

	"github.com/yukkes/scriptgo/packages/go-runtime/core"
)

func readByteText(path core.Text, mask byte) (core.Text, bool) {
	data, err := os.ReadFile(path.UTF8())
	if err != nil {
		return "", false
	}
	text := make([]byte, len(data)*2)
	for i, b := range data {
		text[2*i+1] = b & mask
	}
	return core.Text(text), true
}

// ASCII clears the highest bit of every input byte, as Node's decoder
// does. Latin1 maps the full input byte to its corresponding UTF-16 unit.
func ASCII(path core.Text) (core.Text, bool)  { return readByteText(path, 0x7f) }
func Latin1(path core.Text) (core.Text, bool) { return readByteText(path, 0xff) }

// UTF16LE leaves the BOM and all surrogate units intact. A final byte
// without a partner is ignored, matching Buffer's UTF-16LE decoder.
func UTF16LE(path core.Text) (core.Text, bool) {
	data, err := os.ReadFile(path.UTF8())
	if err != nil {
		return "", false
	}
	data = data[:len(data)&^1]
	for i := 0; i < len(data); i += 2 {
		data[i], data[i+1] = data[i+1], data[i]
	}
	return core.Text(data), true
}
