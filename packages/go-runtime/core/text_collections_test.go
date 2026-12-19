package core

import "testing"

func TestTextCollectionsKeepCodeUnitKeysAndLiveOrder(t *testing.T) {
	high, low := Text("\xd8\x00"), Text("\xdc\x00")
	m := NewTextMap[Text]().Set(high, asciiText("high")).Set(low, asciiText("low"))
	if m.Size() != 2 || !m.Has(high) || !m.Has(low) {
		t.Fatal("distinct UTF-16 surrogates collapsed")
	}
	m.IterEnter()
	defer m.IterExit()
	if m.IterKey(0) != high {
		t.Fatal("the first insertion moved")
	}
	m.Delete(low)
	m.Set(low, asciiText("later"))
	if m.IterLive(1) || m.IterKey(2) != low || m.IterValue(2) != asciiText("later") {
		t.Fatal("deletion or reinsertion corrupted a live cursor")
	}
	s := NewTextSet().Add(high).Add(low).Add(high)
	if s.Size() != 2 || s.IterKey(0) != high || s.IterKey(1) != low || !s.Delete(low) || s.Has(low) {
		t.Fatal("set lost raw code-unit uniqueness or insertion order")
	}
}
