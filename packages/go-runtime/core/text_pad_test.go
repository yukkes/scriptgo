package core

import "testing"

func TestPaddingCanSplitASurrogatePair(t *testing.T) {
	const (
		value Text = "\x00v"
		fill  Text = "\xd8\x3d\xde\x00"
		high  Text = "\xd8\x3d"
	)
	if got := value.PadStart(2, fill); got != high+value {
		t.Fatalf("raw start bytes = %x, want %x", string(got), string(high+value))
	}
	if got := value.PadEnd(2, fill); got != value+high {
		t.Fatalf("raw end bytes = %x, want %x", string(got), string(value+high))
	}
	if value.PadStart(10, "") != value || value.PadEnd(0, fill) != value {
		t.Fatal("empty fill or short target must return unchanged text")
	}
}
