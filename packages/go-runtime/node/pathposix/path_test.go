package pathposix

import "testing"

func ascii(a string) text {
	out := make([]byte, 2*len(a))
	for i := range a {
		out[2*i+1] = a[i]
	}
	return text(out)
}

func TestLexicalRootsAndSuffixes(t *testing.T) {
	if got := Dirname(ascii("//name")); got != ascii("//") {
		t.Errorf("double-root dirname = %q", got.UTF8())
	}
	if got := Basename(ascii("/x/y"), ascii("y")); got != ascii("y") {
		t.Errorf("matching component suffix = %q", got.UTF8())
	}
	if got := Basename(ascii("y"), ascii("y")); got != "" {
		t.Errorf("matching whole pathname suffix = %q", got.UTF8())
	}
	if got := Join(ascii(""), ascii("/a"), ascii(".."), ascii("../x/")); got != ascii("/x/") {
		t.Errorf("resolved-root join = %q", got.UTF8())
	}
	if got := Normalize(ascii("a//../")); got != ascii("./") {
		t.Errorf("relative trailing separator = %q", got.UTF8())
	}
}

func TestPreservesIsolatedUTF16Surrogate(t *testing.T) {
	const surrogate text = "\xd8\x00"
	path := slash + surrogate + ascii(".txt")
	if got := Basename(path, ascii(".txt")); got != surrogate {
		t.Errorf("basename changed source UTF-16 units: %x", []byte(got))
	}
	if got := Normalize(path + slash + ascii("m/..")); got != path {
		t.Errorf("normalize changed source UTF-16 units: %x", []byte(got))
	}
}
