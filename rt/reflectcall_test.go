package rt

import (
	"strings"
	"testing"
)

func TestReflectCallAndAdapt(t *testing.T) {
	typed := func(s string, n float64, o Opt[string]) bool { return s == "a" && n == 2 && o.Ok && o.V == "x" }
	if r := CallDynamic(typed, "a", 2.0, "x"); r != true {
		t.Fatalf("reflect call: %v", r)
	}
	base := func(p string, suffix ...string) string {
		if len(suffix) > 0 {
			return strings.TrimSuffix(p, suffix[0])
		}
		return p
	}
	f := AdaptFunc[func(string, Opt[string]) string](base)
	if f("a.ts", Some(".ts")) != "a" || f("a.ts", None[string]()) != "a.ts" {
		t.Fatal("adapt")
	}
}
