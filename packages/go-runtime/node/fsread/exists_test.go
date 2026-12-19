package fsread

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/yukkes/scriptgo/packages/go-runtime/core"
)

func TestExistsHandlesTypedFilePaths(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "known file")
	if err := os.WriteFile(file, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	check := func(path string, want bool) {
		t.Helper()
		if got := Exists(core.TextFromUTF8([]byte(path))); got != want {
			t.Errorf("Exists(%q) = %t, want %t", path, got, want)
		}
	}
	check(file, true)
	check(root, true)
	check(filepath.Join(root, "missing"), false)
	check("", false)
	check(file+"\x00suffix", false)
	if runtime.GOOS != "windows" {
		check(file+"/", false)
		check(root+"/", true)
		for _, row := range []struct {
			target, name string
			want         bool
		}{{"known file", "ok", true}, {"missing", "dangling", false}, {"loop", "loop", false}} {
			link := filepath.Join(root, row.name)
			if err := os.Symlink(row.target, link); err != nil {
				t.Fatal(err)
			}
			check(link, row.want)
		}
	}
}
