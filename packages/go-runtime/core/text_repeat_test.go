package core

import "testing"

func TestRepeatRetainsCodeUnitBoundaries(t *testing.T) {
	const a Text = "\xd8\x00\x00a\xdc\x00"
	if got := a.Repeat(2); got != a+a {
		t.Errorf("Repeat(2) units %x", string(got))
	}
	const cross Text = "\xdc\x00\xd8\x00"
	if got := cross.Repeat(2).UTF8(); got != "�𐀀�" {
		t.Errorf("Repeat joined surrogate boundary = %q", got)
	}
	if got := a.Repeat(0); got != "" {
		t.Errorf("Repeat(0) units %x", string(got))
	}
}
