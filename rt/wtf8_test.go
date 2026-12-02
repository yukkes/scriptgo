package rt

import "testing"

func TestLoneSurrogates(t *testing.T) {
	party := "🎉"
	hi, lo := StrCharAt(party, 0), StrCharAt(party, 1)
	if StrLen(hi) != 1 || StrCharCodeAt(hi, 0) != 0xD83C || StrCharCodeAt(lo, 0) != 0xDF89 {
		t.Fatalf("halves: %q %q", hi, lo)
	}
	if got := StrCat(hi, lo); got != party {
		t.Fatalf("hi+lo = %q", got)
	}
	// Char by char, as `out += s[i]` does.
	s, out := "a🎉b😀", ""
	for i := 0.0; i < StrLen(s); i++ {
		out = StrCat(out, StrCharAt(s, i))
	}
	if out != s || StrLen(out) != 6 {
		t.Fatalf("rebuilt %q", out)
	}
	if got := StrCat(StrFromCharCode(0xD83C), StrFromCharCode(0xDF89)); got != party {
		t.Fatalf("fromCharCode: %q", got)
	}
	if got := StrSplit(party, "").Join(""); got != party {
		t.Fatalf("split/join: %q", got)
	}
	if got := StrSlice("x🎉", 1, 2); StrLen(got) != 1 || StrIndexOf(StrCat(got, "y"), "y") != 1 {
		t.Fatalf("slice/indexOf: %q", got)
	}
	if UTF8(hi) != "�" || StrIsWellFormed(hi) || !StrIsWellFormed(party) {
		t.Fatal("UTF8/isWellFormed")
	}
	if got := ToString(JSONStringify(hi)); got != `"\ud83c"` {
		t.Fatalf("stringify: %s", got)
	}
	if got := JSONParse(`"\ud83c"`).(string); got != hi {
		t.Fatalf("parse lone: %q", got)
	}
	if got := JSONParse(`{"k\ud83c":"🎉\n\"x"}`).(*Object); ToString(got.Get("k"+hi)) != "🎉\n\"x" {
		t.Fatalf("parse escapes: %v", JSONStringify(got))
	}
	// Hangul (ED 80..9F) is not a surrogate.
	if k := "한"; StrLen(k) != 1 || hasSurrogate(k) {
		t.Fatal("hangul")
	}
}
