package fsbase64

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yukkes/scriptgo/packages/go-runtime/core"
)

func TestRead(t *testing.T) {
	dir := t.TempDir()
	for _, tt := range []struct {
		name     string
		data     []byte
		std, url string
	}{
		{"three", []byte{0xfb, 0xff, 0xef}, "+//v", "-__v"},
		{"two", []byte{0xff, 0xee}, "/+4=", "_-4"},
		{"one", []byte{0xff}, "/w==", "_w"},
		{"empty", nil, "", ""},
	} {
		path := filepath.Join(dir, tt.name)
		if err := os.WriteFile(path, tt.data, 0o600); err != nil {
			t.Fatal(err)
		}
		text := core.TextFromUTF8([]byte(path))
		if got, ok := Read(text); got.UTF8() != tt.std || !ok {
			t.Errorf("Read(%s) = %q, %v; want %q, true", tt.name, got.UTF8(), ok, tt.std)
		}
		if got, ok := ReadURL(text); got.UTF8() != tt.url || !ok {
			t.Errorf("ReadURL(%s) = %q, %v; want %q, true", tt.name, got.UTF8(), ok, tt.url)
		}
	}
	missing := core.TextFromUTF8([]byte(filepath.Join(dir, "missing")))
	for name, read := range map[string]func(core.Text) (core.Text, bool){"Read": Read, "ReadURL": ReadURL} {
		if got, ok := read(missing); got != "" || ok {
			t.Errorf("%s(missing) = %q, %v; want empty, false", name, got.UTF8(), ok)
		}
	}
}
