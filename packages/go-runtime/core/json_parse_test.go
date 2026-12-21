package core

import (
	"math"
	"strings"
	"testing"
)

func TestParseTypedJSONOwnKeysAndUTF16(t *testing.T) {
	parsed, ex := ParseTypedJSON(asciiText(`{"z":-0,"2":"\uD800","1":1,"x":[true,1e999],"z":-0}`))
	if ex != nil {
		t.Fatal(ex)
	}
	z, present := parsed.Own(asciiText("z"))
	if !present || z.Scalar.Num != 0 || !math.Signbit(z.Scalar.Num) {
		t.Fatal("lost negative-zero own property")
	}
	out, ex := JSONStringifyTyped(parsed.JSONView(), nil, "", nil)
	if ex != nil || out.NarrowText().UTF8() != `{"1":1,"2":"\ud800","z":0,"x":[true,null]}` {
		t.Fatalf("wrong typed JSON output: %v, %v", out, ex)
	}
}
func TestParseTypedJSONDiagnosticsAndDepth(t *testing.T) {
	for _, c := range []struct{ s, kind, message string }{
		{"{\r\n\"host\": \"x\",\r\n}", "SyntaxError", "Expected double-quoted property name in JSON at position 17 (line 3 column 1)"},
		{`{"host":"x","port":01}`, "SyntaxError", "Unexpected number in JSON at position 20 (line 1 column 21)"},
		{`{"host":"x"} true`, "SyntaxError", "Unexpected non-whitespace character after JSON at position 13 (line 1 column 14)"},
		{strings.Repeat("[", 1001) + "0" + strings.Repeat("]", 1001), "RangeError", "Maximum call stack size exceeded"},
	} {
		_, ex := ParseTypedJSON(asciiText(c.s))
		if ex == nil {
			t.Fatal("unexpected success")
		}
		e := ex.Value.NarrowError()
		if e.Name().UTF8() != c.kind || e.Message().UTF8() != c.message {
			t.Fatalf("unexpected %s: %s", e.Name().UTF8(), e.Message().UTF8())
		}
	}
}
