package rt

import (
	"reflect"
	"testing"
)

type sampleStruct struct {
	A      string
	B      float64
	X_rest *Object
	X_keys *Keys
}

var sampleStructFields = NewFieldOrder("a", "b")

func (s *sampleStruct) XKeys() (**Keys, *FieldOrder) { return &s.X_keys, sampleStructFields }

func TestCloneStruct(t *testing.T) {
	// Nil source produces a fresh zero struct without mutating kl.
	var klNil KeyList
	zero := CloneStruct((*sampleStruct)(nil), &klNil)
	if zero == nil || zero.A != "" || zero.B != 0 || zero.X_rest != nil {
		t.Fatalf("CloneStruct(nil) = %+v, want zero struct", zero)
	}
	if len(klNil.names) != 0 {
		t.Fatalf("expected empty KeyList for nil source, got %v", klNil.names)
	}

	// Non-nil source copies fields, clones X_rest independently, and populates kl.
	rest := NewObject("extra", "orig")
	src := &sampleStruct{A: "hello", B: 42, X_rest: rest}
	var kl KeyList
	clone := CloneStruct(src, &kl)
	if clone == src {
		t.Fatalf("CloneStruct returned same pointer")
	}
	if clone.A != "hello" || clone.B != 42 {
		t.Fatalf("cloned fields = (%q, %v), want (%q, %v)", clone.A, clone.B, "hello", 42.0)
	}
	if clone.X_rest == nil || clone.X_rest == src.X_rest {
		t.Fatalf("expected independent X_rest clone")
	}
	clone.X_rest.Put("extra", "mutated")
	if got := src.X_rest.Get("extra"); got != "orig" {
		t.Fatalf("mutating clone.X_rest leaked to src: got %v, want orig", got)
	}

	// KeyList captures src's keys in order, and preserves custom key order from src.
	wantRecorded := []string{"a", "b", "extra"}
	if !reflect.DeepEqual(kl.names, wantRecorded) {
		t.Fatalf("kl.names = %v, want %v", kl.names, wantRecorded)
	}

	// Cloning a struct with non-default key order preserves that order in kl and clone.
	src.X_keys = &Keys{names: []string{"b", "extra", "a"}}
	var klCustom KeyList
	clone2 := CloneStruct(src, &klCustom)
	klCustom.Apply(clone2)
	wantCustom := []string{"b", "extra", "a"}
	if !reflect.DeepEqual(ObjectKeysAny(clone2), wantCustom) {
		t.Fatalf("ObjectKeysAny(clone2) = %v, want %v", ObjectKeysAny(clone2), wantCustom)
	}
}
