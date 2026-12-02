package path

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// TestAgainstNode compares both flavors with Node on the cases
// testdata/node-cases.mjs writes (PATH_CASES names the file).
func TestAgainstNode(t *testing.T) {
	f := os.Getenv("PATH_CASES")
	if f == "" {
		t.Skip()
	}
	var data struct {
		Cwd   string
		Cases [][]any
	}
	b, _ := os.ReadFile(f)
	json.Unmarshal(b, &data)
	os.Chdir(data.Cwd)
	bad := 0
	for _, c := range data.Cases {
		a := Posix
		if c[0] == "win32" {
			a = Win32
		}
		var args []string
		for _, x := range c[2].([]any) {
			args = append(args, x.(string))
		}
		arg := func(i int) string { return args[i] }
		var got any
		switch c[1] {
		case "normalize":
			got = a.Normalize(arg(0))
		case "dirname":
			got = a.Dirname(arg(0))
		case "basename":
			got = a.Basename(arg(0), args[1:]...)
		case "extname":
			got = a.Extname(arg(0))
		case "isAbsolute":
			got = a.IsAbsolute(arg(0))
		case "parse":
			p := a.Parse(arg(0))
			got = map[string]any{"root": p.Root, "dir": p.Dir, "base": p.Base, "ext": p.Ext, "name": p.Name}
		case "resolve":
			got = a.Resolve(args...)
		case "toNamespacedPath":
			got = a.ToNamespacedPath(arg(0))
		case "join":
			got = a.Join(args...)
		case "relative":
			got = a.Relative(arg(0), arg(1))
		}
		if !reflect.DeepEqual(got, c[3]) {
			bad++
			if bad < 40 {
				t.Errorf("%s.%s(%q) = %q, node %q", c[0], c[1], args, got, c[3])
			}
		}
	}
	t.Logf("%d/%d differ", bad, len(data.Cases))
}
