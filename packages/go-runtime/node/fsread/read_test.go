package fsread

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yukkes/scriptgo/packages/go-runtime/core"
)

func TestReadUTF8AndMissingFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "input.txt")
	if err := os.WriteFile(file, []byte{'A', 0xe2, 0x82, '!'}, 0o600); err != nil {
		t.Fatal(err)
	}
	got, ok := UTF8(core.TextFromUTF8([]byte(file)))
	if !ok || got.UTF8() != "A�!" {
		t.Fatalf("UTF8 = %q, %v", got.UTF8(), ok)
	}
	if _, ok := UTF8(core.TextFromUTF8([]byte(filepath.Join(dir, "missing")))); ok {
		t.Fatal("missing file reported success")
	}
}
