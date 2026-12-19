package fshex

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yukkes/scriptgo/packages/go-runtime/core"
)

func TestRead(t *testing.T) {
	dir := t.TempDir()
	for _, tt := range []struct {
		name string
		data []byte
		want string
	}{
		{"bytes", []byte{0x00, 0x2f, 0xff}, "002fff"},
		{"empty", nil, ""},
	} {
		path := filepath.Join(dir, tt.name)
		if err := os.WriteFile(path, tt.data, 0o600); err != nil {
			t.Fatal(err)
		}
		got, ok := Read(core.TextFromUTF8([]byte(path)))
		if got.UTF8() != tt.want || !ok {
			t.Errorf("Read(%s) = %q, %v; want %q, true", tt.name, got.UTF8(), ok, tt.want)
		}
	}
	if got, ok := Read(core.TextFromUTF8([]byte(filepath.Join(dir, "missing")))); got != "" || ok {
		t.Errorf("Read(missing) = %q, %v; want empty, false", got.UTF8(), ok)
	}
}
