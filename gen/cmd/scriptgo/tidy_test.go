package main

import (
	"strings"
	"testing"
)

// formatGo drops only redundant parentheses and flips !(a == b) only where
// the meaning stays.
func TestFormatGo(t *testing.T) {
	src := `package p

func f(a, b, c bool, m map[bool]int, x, y, z float64) (bool, int, float64) {
	if !(a == b) {
		return c == !(a != b), m[!(a == c)], x - (y - z)
	}
	v := !(a != b) && !(b == c) && ((a && b) && c)
	_ = v
	if (S{}) == (S{}) {
	}
	return !(a == b) == c, 0, (x * y) + -(z)
}

type S struct{}
`
	want := `package p

func f(a, b, c bool, m map[bool]int, x, y, z float64) (bool, int, float64) {
	if a != b {
		return c == (a == b), m[!(a == c)], x - (y - z)
	}
	v := a == b && b != c && a && b && c
	_ = v
	if (S{}) == (S{}) {
	}
	return a != b == c, 0, x*y + -z
}

type S struct{}
`
	out, err := formatGo([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != want {
		t.Errorf("got\n%s\nwant\n%s", out, want)
	}
	if strings.Contains(string(out), "((") {
		t.Error("nested parentheses left")
	}
}
