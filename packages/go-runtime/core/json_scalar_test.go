package core

import (
	"math"
	"testing"
)

func TestJSONScalarDoesNotLoseSurrogatesOrHTMLEscape(t *testing.T) {
	const lone Text = "\xd8\x00"
	got := JSONQuote(TextFromUTF8([]byte("<>&\x00\n")) + lone)
	if got.UTF8() != `"<>&\u0000\n\ud800"` {
		t.Fatalf("quoted = %q", got.UTF8())
	}
	if JSONNumber(math.NaN()) != jsonNull || JSONNumber(math.Inf(-1)) != jsonNull ||
		JSONNumber(math.Copysign(0, -1)).UTF8() != "0" {
		t.Fatal("NaN, infinity or negative zero did not use the JSON spelling")
	}
}
