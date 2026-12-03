package rt

import (
	"runtime"
	"strings"
	"testing"
)

func TestStrAppendBranches(t *testing.T) {
	a := strings.Repeat("x", 300)
	s1 := StrCat(a, "1")
	s2 := StrCat(s1, strings.Repeat("y", 300)) // grows into spare capacity
	s3 := StrCat(s1, strings.Repeat("z", 300)) // s1 no longer ends at the written end: copies
	s4 := StrCat(s2, "!")
	if s1 != a+"1" || s2 != a+"1"+strings.Repeat("y", 300) || s3 != a+"1"+strings.Repeat("z", 300) || s4 != s2+"!" {
		t.Fatal("wrong concatenation")
	}
	// A suffix of a grown string extends too.
	tail := s4[10:]
	s5 := StrCat(tail, strings.Repeat("w", 300))
	if s5 != s4[10:]+strings.Repeat("w", 300) || s4 != s2+"!" {
		t.Fatal("suffix append corrupted")
	}
}

func allocated(f func()) uint64 {
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	f()
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
}

func TestStrAppendLinear(t *testing.T) {
	build := func(n int) func() {
		return func() {
			s, other := "", ""
			for i := 0; i < n; i++ {
				s = StrCat(s, "0123456789abcdef0123456789abcdef")
				other = StrCat(other, "ABCDEFGHIJKLMNOPQRSTUVWXYZ012345") // interleaved growth
			}
			if len(s) != 32*n || len(other) != 32*n {
				panic("len")
			}
		}
	}
	small, large := allocated(build(2000)), allocated(build(20000))
	if r := float64(large) / float64(small); r > 25 {
		t.Fatalf("allocation grew %.1fx for 10x the text", r)
	}
}
