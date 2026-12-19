package core

import "testing"

func TestECMAScriptTrimKeepsNonSpaceCodeUnits(t *testing.T) {
	const (
		left  Text = "\xfe\xff\x00\x20\x00\x09"
		right Text = "\x20\x09\x20\x29\x30\x00"
		mid   Text = "\x00\x85\x18\x0e\x20\x0b\xd8\x00\x00A"
	)
	s := left + mid + right
	if got := s.TrimStart(); got != mid+right {
		t.Errorf("TrimStart bytes %x, want %x", string(got), string(mid+right))
	}
	if got := s.TrimEnd(); got != left+mid {
		t.Errorf("TrimEnd bytes %x, want %x", string(got), string(left+mid))
	}
	if got := s.Trim(); got != mid {
		t.Errorf("Trim bytes %x, want %x", string(got), string(mid))
	}
	if (left+right).Trim() != "" || Text("").Trim() != "" {
		t.Fatal("whitespace-only or empty text must trim to empty")
	}
}
