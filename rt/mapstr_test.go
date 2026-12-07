package rt

import "testing"

func TestMapStringKeyNoAlloc(t *testing.T) {
	small := NewMap[string, float64]()
	small.Set("a", 1)
	big := NewMap[string, float64]()
	for _, k := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l", "m", "n", "o", "p", "q", "r"} {
		big.Set(k, 2)
	}
	big.Delete("b")
	set := NewSet[string]()
	set.Add("x")
	key := string([]byte("a"))
	n := testing.AllocsPerRun(100, func() {
		_ = small.Get(key)
		_ = big.GetValue(key)
		_ = big.Has("b")
		_ = set.Has(key)
	})
	if n != 0 {
		t.Errorf("string-key lookups allocate %v times", n)
	}
	if small.Get("a") != 1 || big.GetValue("b") != Undefined || big.Has("b") || !big.Has("r") || !set.Has("x") || set.Has("y") {
		t.Error("string-key lookups give wrong results")
	}
	small.Delete("a")
	if small.Has("a") || small.GetValue("a") != Undefined {
		t.Error("deleted key still found")
	}
}
