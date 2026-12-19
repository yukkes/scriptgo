package core

import "testing"

func TestJoinBoundedTextArray(t *testing.T) {
	a := NewArray[Text]()
	comma := TextFromUTF8([]byte(","))
	if got := JoinBoundedTextArray(a, comma); got != "" {
		t.Fatalf("empty join produced %q", got)
	}
	// Internally retain code units and never treat a hole or a present
	// undefined slot as the string "undefined".
	a.ResizeValid(4)
	a.Set(1, Text("\xd8\x00"))
	a.SetUndefined(2)
	a.Set(3, TextFromUTF8([]byte("x")))
	want := comma + Text("\xd8\x00") + comma + comma + TextFromUTF8([]byte("x"))
	if got := JoinBoundedTextArray(a, comma); got != want {
		t.Fatalf("UTF-16 join got bytes %x, want %x", string(got), string(want))
	}
}
