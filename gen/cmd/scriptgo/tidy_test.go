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

// A long call goes one argument per line; a raw string stays as written.
func TestFormatGoWrap(t *testing.T) {
	long := strings.Repeat("x", 60)
	src := "package p\n\nfunc g(a ...string) string { return \"\" }\n\nvar v = g(\"" + long + "\", \"" + long + "\", g(\"a\", \"b\", \"c\"))\n\nvar r = `\ng(\"" + long + "\", \"" + long + "\", \"" + long + "\")\n`\n"
	out, err := formatGo([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	want := "var v = g(\n\t\"" + long + "\",\n\t\"" + long + "\",\n\tg(\"a\", \"b\", \"c\"),\n)\n"
	if !strings.Contains(string(out), want) {
		t.Errorf("not wrapped:\n%s", out)
	}
	if !strings.Contains(string(out), "`\ng(\""+long+"\", \""+long+"\", \""+long+"\")\n`") {
		t.Errorf("raw string changed:\n%s", out)
	}
}

// A variadic call and a composite literal in a long line.
func TestFormatGoWrapVariadic(t *testing.T) {
	long := strings.Repeat("y", 70)
	src := "package p\n\ntype T struct{ A, B string }\n\nfunc g(a ...string) string { return \"\" }\n\nvar xs = []string{\"" + long + "\"}\nvar v = g(\"" + long + "\", \"" + long + "\", xs...)\nvar w = &T{A: \"" + long + "\", B: \"" + long + "\" + \"" + long + "\"}\n"
	out, err := formatGo([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "\txs...,\n)") || !strings.Contains(string(out), "&T{\n\tA: ") {
		t.Errorf("not wrapped as expected:\n%s", out)
	}
}

// A long function signature goes one parameter per line.
func TestFormatGoWrapParams(t *testing.T) {
	src := "package p\n\nfunc f(" + strings.Repeat("a", 50) + " int, " + strings.Repeat("b", 50) + " ...string) (" + strings.Repeat("c", 30) + " int, d error) {\n\treturn 0, nil\n}\n"
	out, err := formatGo([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "func f(\n\t"+strings.Repeat("a", 50)+" int,\n\t"+strings.Repeat("b", 50)+" ...string,\n)") {
		t.Errorf("not wrapped:\n%s", out)
	}
}
