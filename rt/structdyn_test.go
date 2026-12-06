package rt

import (
	"math"
	"reflect"
	"runtime"
	"strings"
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

type sampleMarker interface {
	isSampleMarker()
}
type sampleImpl struct{}

func (*sampleImpl) isSampleMarker() {}

type opt2Struct struct {
	A      string
	Tag    sampleMarker
	Dyn    Value
	X_rest *Object
	X_keys *Keys
}

var opt2StructFields = &FieldOrder{Names: "a\x00tag\x00dyn", Opts: "012"}

func (s *opt2Struct) XKeys() (**Keys, *FieldOrder) { return &s.X_keys, opt2StructFields }

type hasLenStruct struct {
	Length float64
	X_rest *Object
	X_keys *Keys
}

var hasLenFields = NewFieldOrder("length")

func (s *hasLenStruct) XKeys() (**Keys, *FieldOrder) { return &s.X_keys, hasLenFields }

func TestKeyFreshCloneDeleteAndDynamicSet(t *testing.T) {
	s := &sampleStruct{}
	KeyFresh(s)
	KeyTouch(s, "b")
	s.B = 1
	// Cloning during construction must not share the mutable fresh Keys.
	snap := CloneStruct(s, nil)
	if snap.X_keys == s.X_keys || (snap.X_keys != nil && snap.X_keys.fresh) {
		t.Fatalf("CloneStruct leaked fresh Keys: snap=%+v src=%+v", snap.X_keys, s.X_keys)
	}
	// Deleting during construction must keep fresh=true.
	KeyDelete(s, "b")
	if !s.X_keys.fresh {
		t.Fatalf("KeyDelete cleared fresh flag")
	}
	// Dynamic write to a required field during construction must record order.
	structSetField(s, "b", float64(2))
	structSetField(s, "a", "hi")
	KeyDone(s)

	want := []string{"b", "a"}
	if got := ObjectKeysAny(s); !reflect.DeepEqual(got, want) {
		t.Fatalf("ObjectKeysAny(s) = %v, want %v", got, want)
	}
}

func TestOpts2AndNonEmptyIfacePresence(t *testing.T) {
	// Dynamic conversion from an object without "dyn" must not materialize "dyn".
	raw := NewObject("a", "ok")
	s := AsStruct[*opt2Struct](raw)
	if got := ObjectKeysAny(s); !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("ObjectKeysAny(AsStruct) = %v, want [a]", got)
	}
	if HasProp(s, "dyn") {
		t.Fatalf("absent Opts=='2' field reported as present")
	}

	// Explicit dynamic write of nil (undefined) to Opts=='2' marks it present.
	structSetField(s, "dyn", nil)
	if !HasProp(s, "dyn") {
		t.Fatalf("assigned undefined Opts=='2' field reported as absent")
	}
	if got := ObjectKeysAny(s); !reflect.DeepEqual(got, []string{"a", "dyn"}) {
		t.Fatalf("ObjectKeysAny after dyn=nil = %v, want [a dyn]", got)
	}

	// Non-empty interface presence via presTable.
	if HasProp(s, "tag") {
		t.Fatalf("nil iface field reported as present")
	}
	KeyTouch(s, "tag")
	s.Tag = &sampleImpl{}
	if !HasProp(s, "tag") {
		t.Fatalf("non-nil iface field reported as absent")
	}
	if got := ObjectKeysAny(s); !reflect.DeepEqual(got, []string{"a", "dyn", "tag"}) {
		t.Fatalf("ObjectKeysAny after tag = %v, want [a dyn tag]", got)
	}
}

func TestStructFromDynPrimitives(t *testing.T) {
	if got := AsStruct[*sampleStruct](false); got != nil {
		t.Fatalf("AsStruct(false) = %+v, want nil", got)
	}
	if got := AsStruct[*sampleStruct](""); got != nil {
		t.Fatalf("AsStruct(\"\") for struct without length = %+v, want nil", got)
	}
	if got := AsStruct[*sampleStruct](true); got == nil {
		t.Fatalf("AsStruct(true) = nil, want non-nil (truthy)")
	}
	if got := AsStruct[*hasLenStruct]("hello"); got == nil || got.Length != 5 {
		t.Fatalf("AsStruct(\"hello\") = %+v, want Length=5", got)
	}
	if got := AsStruct[*hasLenStruct](""); got == nil || got.Length != 0 {
		t.Fatalf("AsStruct(\"\") for HasLength = %+v, want Length=0", got)
	}
}

func TestStrBigWeakCache(t *testing.T) {
	// True compile-time constant string (non-heap RODATA) must not panic on AddCleanup.
	const c64 = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	const c512 = c64 + c64 + c64 + c64 + c64 + c64 + c64 + c64
	const c4096 = c512 + c512 + c512 + c512 + c512 + c512 + c512 + c512
	if StrLen(c4096) != 4096 {
		t.Fatalf("StrLen(c4096) = %v, want 4096", StrLen(c4096))
	}
	staticBig := strings.Repeat("a", 5000)
	if StrLen(staticBig) != 5000 {
		t.Fatalf("StrLen(staticBig) = %v, want 5000", StrLen(staticBig))
	}
	// Heap string + substring with non-ASCII characters.
	makeHeap := func() string {
		b := make([]byte, 5000)
		for i := range b {
			b[i] = 'x'
		}
		return string(b) + "あ"
	}
	s := makeHeap()
	if StrLen(s) != 5001 {
		t.Fatalf("StrLen(heap) = %v, want 5001", StrLen(s))
	}
	if StrCharCodeAt(s, 5000) != 0x3042 {
		t.Fatalf("StrCharCodeAt = %v, want 0x3042", StrCharCodeAt(s, 5000))
	}
	sub := s[100:]
	if StrLen(sub) != 4901 {
		t.Fatalf("StrLen(sub) = %v, want 4901", StrLen(sub))
	}
	// Drop references and trigger GC to ensure weak cleanup does not crash.
	s, sub = "", ""
	runtime.GC()
	runtime.GC()
}

func TestArrayIndexAndKeysTrie(t *testing.T) {
	cases := []struct {
		k    string
		want uint64
		ok   bool
	}{
		{"", 0, false},
		{"0", 0, true},
		{"00", 0, false},
		{"01", 0, false},
		{"42", 42, true},
		{"4294967294", 4294967294, true},
		{"4294967295", 0, false},
		{"9999999999", 0, false},
		{"10000000000", 0, false},
		{"-1", 0, false},
		{"pos", 0, false},
		{"1a", 0, false},
	}
	for _, tc := range cases {
		got, ok := arrayIndex(tc.k)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Fatalf("arrayIndex(%q) = (%d, %v), want (%d, %v)", tc.k, got, ok, tc.want, tc.ok)
		}
	}

	// Two structs building the same non-default property order must share one *Keys.
	build := func() *opt2Struct {
		x := &opt2Struct{A: "x"}
		KeyTouch(x, "dyn")
		x.Dyn = Undefined
		KeyTouch(x, "tag")
		x.Tag = &sampleImpl{}
		return x
	}
	x1, x2 := build(), build()
	if x1.X_keys == nil || x1.X_keys != x2.X_keys {
		t.Fatalf("expected shared *Keys via trie, got %p vs %p", x1.X_keys, x2.X_keys)
	}
	want := []string{"a", "dyn", "tag"}
	if got := ObjectKeysAny(x1); !reflect.DeepEqual(got, want) {
		t.Fatalf("ObjectKeysAny(x1) = %v, want %v", got, want)
	}
}

func TestBoxNumAndFastIsNilPointer(t *testing.T) {
	negZero := math.Copysign(0, -1)
	if !math.Signbit(BoxNum(negZero).(float64)) {
		t.Fatalf("BoxNum(-0.0) lost negative zero sign bit")
	}
	if math.Signbit(BoxNum(0).(float64)) {
		t.Fatalf("BoxNum(+0.0) gained negative zero sign bit")
	}
	if BoxNum(-1).(float64) != -1 || BoxNum(42).(float64) != 42 || BoxNum(1024).(float64) != 1024 || BoxNum(1025.5).(float64) != 1025.5 {
		t.Fatalf("BoxNum values mismatch")
	}
	var nilS *sampleStruct
	nonNilS := &sampleStruct{}
	if !isNilPointer(nilS) || isNilPointer(nonNilS) {
		t.Fatalf("isNilPointer Ordered failed")
	}
	var nilA *Array[float64]
	if !isNilPointer(nilA) || isNilPointer(NewArray[float64]()) {
		t.Fatalf("isNilPointer goArray failed")
	}
}
