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

func TestSmallObjectAndPromotion(t *testing.T) {
	o := NewObject("b", float64(2), "10", "ten", "2", "two")
	if o.props != nil {
		t.Fatalf("expected inline mode for 3 props")
	}
	wantKeys := []string{"2", "10", "b"}
	if !reflect.DeepEqual(o.keys, wantKeys) {
		t.Fatalf("small keys = %v, want %v", o.keys, wantKeys)
	}
	if o.Get("2") != "two" || o.Get("10") != "ten" || o.Get("b") != float64(2) || o.Get("missing") != Undefined {
		t.Fatalf("small Get mismatch")
	}
	// Accessor in small mode
	var backed Value = "init"
	o.DefineVar("v", func() Value { return backed }, func(x Value) { backed = x })
	if o.props != nil {
		t.Fatalf("expected inline mode for 4 props")
	}
	o.Put("v", "updated")
	if o.Get("v") != "updated" || backed != "updated" {
		t.Fatalf("small DefineVar mismatch: get=%v backed=%v", o.Get("v"), backed)
	}
	// Delete in small mode
	o.Delete("10")
	if !reflect.DeepEqual(o.keys, []string{"2", "b", "v"}) || o.Has("10") || o.Get("b") != float64(2) || o.Get("v") != "updated" {
		t.Fatalf("small Delete corrupted state: keys=%v", o.keys)
	}
	// Promote on 5th property
	o.Put("c", float64(3))
	o.Put("d", float64(4))
	if o.props == nil {
		t.Fatalf("expected map promotion at 5 props")
	}
	if !reflect.DeepEqual(o.keys, []string{"2", "b", "v", "c", "d"}) || o.Get("2") != "two" || o.Get("d") != float64(4) {
		t.Fatalf("post-promote state mismatch: keys=%v", o.keys)
	}
	// DefineHidden promotes from small mode
	o2 := NewObject("a", float64(1))
	o2.DefineHidden("h", float64(9))
	if o2.props == nil || !o2.Has("h") || o2.Get("h") != float64(9) || !reflect.DeepEqual(o2.keys, []string{"a"}) {
		t.Fatalf("DefineHidden from small mode failed: keys=%v", o2.keys)
	}
}

func TestConstructPoolAndNesting(t *testing.T) {
	// Struct constructor using IsNewTarget (pooled object is discarded and reused).
	var inner ThisFunc
	inner = func(this Value, args ...Value) Value {
		if IsNewTarget(this) {
			return &sampleStruct{B: ToNumber(args[0])}
		}
		return Undefined
	}
	var outer ThisFunc
	outer = func(this Value, args ...Value) Value {
		if !IsNewTarget(this) {
			t.Fatalf("expected outer IsNewTarget to be true")
		}
		child := Construct(inner, float64(42))
		return NewObject("child", child)
	}
	for i := 0; i < 10; i++ {
		res := Construct(outer)
		o, ok := res.(*Object)
		if !ok {
			t.Fatalf("expected *Object, got %T", res)
		}
		child, ok := o.Get("child").(*sampleStruct)
		if !ok || child.B != 42 {
			t.Fatalf("child mismatch: %#v", o.Get("child"))
		}
	}
	// Normal JS constructor that mutates this and returns undefined must NOT pool this.
	var plain ThisFunc = func(this Value, args ...Value) Value {
		this.(*Object).Put("x", args[0])
		return Undefined
	}
	a := Construct(plain, float64(1)).(*Object)
	b := Construct(plain, float64(2)).(*Object)
	if a == b || a.Get("x") != float64(1) || b.Get("x") != float64(2) {
		t.Fatalf("plain constructors aliased or lost state: a=%v b=%v", a.Get("x"), b.Get("x"))
	}
	if IsNewTarget(a) {
		t.Fatalf("IsNewTarget should be false after Construct returns")
	}
	// Throwing constructor must clear constructing flag even if this escaped.
	var escaped Value
	var throwing ThisFunc = func(this Value, args ...Value) Value {
		escaped = this
		Throw(NewError("boom"))
		return Undefined
	}
	func() {
		defer func() { _ = recover() }()
		Construct(throwing)
	}()
	if IsNewTarget(escaped) {
		t.Fatalf("IsNewTarget should be false after throwing Construct")
	}
}

func TestRegExpPositions(t *testing.T) {
	// ASCII fast path
	re := NewRegExp("foo", "g")
	if !re.Test("bar foo baz") || re.LastIndex != 7 {
		t.Fatalf("ASCII Test failed: lastIndex=%v", re.LastIndex)
	}
	if re.Test("bar foo baz") || re.LastIndex != 0 {
		t.Fatalf("ASCII Test 2nd call failed: lastIndex=%v", re.LastIndex)
	}
	if got := StrSearch("abc foo", NewRegExp("foo")); got != 4 {
		t.Fatalf("ASCII StrSearch = %v, want 4", got)
	}
	if got := StrReplaceRe("abc", NewRegExp("zzz"), "!"); got != "abc" {
		t.Fatalf("ASCII no-match StrReplaceRe = %q, want %q", got, "abc")
	}
	if got := StrReplaceRe("a1b2", NewRegExp("[0-9]", "g"), "X"); got != "aXbX" {
		t.Fatalf("ASCII StrReplaceRe = %q, want %q", got, "aXbX")
	}
	// Non-ASCII BMP (UTF-8 multi-byte, 1 UTF-16 code unit per rune)
	bmp := "あいうfooえお"
	if got := StrSearch(bmp, NewRegExp("foo")); got != 3 {
		t.Fatalf("BMP StrSearch = %v, want 3", got)
	}
	if got := StrReplaceRe(bmp, NewRegExp("foo"), "BAR"); got != "あいうBARえお" {
		t.Fatalf("BMP StrReplaceRe = %q", got)
	}
	// Astral (surrogate pair: 2 UTF-16 code units)
	astral := "😀foo😀bar"
	if got := StrSearch(astral, NewRegExp("foo")); got != 2 {
		t.Fatalf("Astral StrSearch = %v, want 2", got)
	}
	reA := NewRegExp("bar", "g")
	reA.LastIndex = 7 // 😀(2) + foo(3) + 😀(2) = 7
	m := reA.Exec(astral)
	ma, ok := m.(*MatchArray)
	if !ok || ma.Index != 7 || reA.LastIndex != 10 {
		t.Fatalf("Astral Exec mismatch: %#v lastIndex=%v", m, reA.LastIndex)
	}
	// Nested RegExp inside replace callback
	nested := StrReplaceReFunc("a1b2", NewRegExp("[0-9]", "g"), func(groups []Value, offset float64, input string) string {
		if NewRegExp("2").Test(ToString(groups[0])) {
			return "TWO"
		}
		return "ONE"
	})
	if nested != "aONEbTWO" {
		t.Fatalf("nested StrReplaceReFunc = %q, want %q", nested, "aONEbTWO")
	}
}

func TestTypedCallMethod(t *testing.T) {
	// Direct fast-path typed calls on *Object (0..4 args and void).
	o := NewObject(
		"f0", func() float64 { return 7 },
		"f1", func(a string) string { return a + "!" },
		"f2", func(a float64, b Opt[bool]) float64 {
			if b.Ok && b.V {
				return a * 2
			}
			return a
		},
		"f3", func(a, b, c float64) float64 { return a + b + c },
		"f4", func(a, b, c, d float64) float64 { return a + b + c + d },
		"v0", func() {},
		"nilFn", (func() float64)(nil),
	)
	if got := CallMethod0[float64](o, "f0"); got != 7 {
		t.Fatalf("CallMethod0 = %v, want 7", got)
	}
	if got := CallMethod1[string, string](o, "f1", 1, "hi"); got != "hi!" {
		t.Fatalf("CallMethod1 = %q, want hi!", got)
	}
	if got := CallMethod2[float64, Opt[bool], float64](o, "f2", 1, 5, None[bool]()); got != 5 {
		t.Fatalf("CallMethod2 omitted opt = %v, want 5", got)
	}
	if got := CallMethod2[float64, Opt[bool], float64](o, "f2", 2, 5, Some(true)); got != 10 {
		t.Fatalf("CallMethod2 present opt = %v, want 10", got)
	}
	if got := CallMethod3[float64, float64, float64, float64](o, "f3", 3, 1, 2, 3); got != 6 {
		t.Fatalf("CallMethod3 = %v, want 6", got)
	}
	if got := CallMethod4[float64, float64, float64, float64, float64](o, "f4", 4, 1, 2, 3, 4); got != 10 {
		t.Fatalf("CallMethod4 = %v, want 10", got)
	}
	CallMethodVoid0(o, "v0")

	// Fallback: signature mismatch + primitive coercion + nArgs trimming.
	var gotArgc int
	o.Put("vararg", func(args ...Value) Value {
		gotArgc = len(args)
		return "42"
	})
	if got := CallMethod2[string, Opt[bool], float64](o, "vararg", 1, "x", None[bool]()); got != 42 || gotArgc != 1 {
		t.Fatalf("fallback mismatch: got=%v argc=%d, want 42 / 1", got, gotArgc)
	}

	// Fallback: typed nil func must throw TypeError, not nil-deref panic.
	var threw Value
	func() {
		defer func() {
			if r := recover(); r != nil {
				if th, ok := r.(*Thrown); ok {
					threw = th.Value
				}
			}
		}()
		CallMethod0[float64](o, "nilFn")
	}()
	if threw == nil {
		t.Fatalf("expected TypeError for nil typed func")
	}

	// Adapted ThisFunc receives receiver via pendingThis on typed fast path.
	var tf ThisFunc = func(this Value, args ...Value) Value {
		return this.(*Object).Get("tag")
	}
	o2 := NewObject("tag", "hello", "getTag", As[func() string](tf))
	if got := CallMethod0[string](o2, "getTag"); got != "hello" {
		t.Fatalf("adapted ThisFunc fast path = %q, want hello", got)
	}
	if pendingThis != nil {
		t.Fatalf("pendingThis leaked: %v", pendingThis)
	}
}

func TestSmallOrderedMapAndPromotion(t *testing.T) {
	m := NewMap[Value, float64]()
	if m.index != nil {
		t.Fatalf("expected lazy nil index on new Map")
	}
	m.Set("a", 1)
	m.Set(math.NaN(), 2)
	m.Set(-0.0, 3)
	if m.index != nil {
		t.Fatalf("expected inline mode for 3 entries")
	}
	if m.Get("a") != 1 || m.Get(math.NaN()) != 2 || m.Get(0.0) != 3 || !m.Has(0.0) {
		t.Fatalf("small Map lookup mismatch")
	}
	// Delete and re-insert must move key to end.
	if !m.Delete("a") || m.Has("a") || m.Size() != 2 {
		t.Fatalf("small Map delete failed")
	}
	m.Set("a", 10)
	// Trigger promotion past mapSmallCap (4 entries including tombstone).
	m.Set("b", 4)
	m.Set("c", 5)
	if m.index == nil {
		t.Fatalf("expected map promotion past mapSmallCap")
	}
	var gotKeys []Value
	var gotVals []float64
	m.Entries(func(k Value, v float64) bool {
		gotKeys = append(gotKeys, k)
		gotVals = append(gotVals, v)
		return true
	})
	if len(gotVals) != 5 || gotVals[0] != 2 || gotVals[1] != 3 || gotVals[2] != 10 || gotVals[3] != 4 || gotVals[4] != 5 {
		t.Fatalf("post-promote order mismatch: keys=%v vals=%v", gotKeys, gotVals)
	}
	m.Clear()
	if m.Size() != 0 || m.index != nil || m.strIndex != nil || m.Has("a") {
		t.Fatalf("Clear did not reset to empty small state")
	}

	// String-only Map promotes to strIndex and can later promoteToAny on non-string key.
	sm := NewMap[Value, float64]()
	for i, k := range []string{"k1", "k2", "k3", "k4", "k5"} {
		sm.Set(k, float64(i+1))
	}
	if sm.strIndex == nil || sm.index != nil {
		t.Fatalf("expected strIndex promotion for string-only Map")
	}
	if sm.Get("k3") != 3 || !sm.Has("k5") || sm.Has(99.0) {
		t.Fatalf("strIndex Map lookup mismatch")
	}
	if !sm.Delete("k2") || sm.Has("k2") || sm.Size() != 4 {
		t.Fatalf("strIndex Map delete failed")
	}
	// Inserting non-string key promotes cleanly to index.
	sm.Set(42.0, 42)
	if sm.index == nil || sm.strIndex != nil || sm.Get("k5") != 5 || sm.Get(42.0) != 42 || sm.Has("k2") {
		t.Fatalf("promoteToAny failed")
	}
}

func TestRecordDedicatedCore(t *testing.T) {
	r := NewRecord[float64](nil, nil)
	r.Set("b", 2)
	r.Set("", 0)
	r.Set("10", 10)
	r.Set("2", 20)
	if r.index != nil {
		t.Fatalf("expected small mode for 4 keys")
	}
	if !r.Has("") || r.Get("") != 0 || r.Elem("") != 0.0 || r.Elem("missing") != Undefined {
		t.Fatalf("small Record lookup mismatch")
	}
	// Delete empty key in small mode
	r.Delete("")
	if r.Has("") {
		t.Fatalf("expected empty key deleted in small mode")
	}
	// Promote past recSmallCap (6)
	for i, k := range []string{"", "c", "d", "e", "f", "g"} {
		r.Set(k, float64(i+100))
	}
	if r.index == nil {
		t.Fatalf("expected Record promotion past recSmallCap")
	}
	// Delete and re-insert empty string key in map mode
	r.Delete("")
	if r.Has("") || r.Elem("") != Undefined {
		t.Fatalf("expected empty key deleted in map mode")
	}
	r.Set("", 999)
	if !r.Has("") || r.Get("") != 999 {
		t.Fatalf("expected empty key re-inserted in map mode")
	}
	// Check JS property order: integer keys ascending ("2", "10"), then others in insertion order ("b", "c", "d", "e", "f", "g", "")
	want := []string{"2", "10", "b", "c", "d", "e", "f", "g", ""}
	got := r.Keys().Items
	if len(got) != len(want) {
		t.Fatalf("keys = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("keys[%d] = %q, want %q (all: %v)", i, got[i], want[i], got)
		}
	}
}

func TestArrayDirectExpando(t *testing.T) {
	a := NewArray("x", "y")
	if _, ok := expandoGet(a, "pos"); ok {
		t.Fatalf("unexpected expando on fresh array")
	}
	SetProp(a, "pos", float64(12))
	if a.expando == nil || GetProp(a, "pos") != float64(12) {
		t.Fatalf("Array direct expando failed: %v", GetProp(a, "pos"))
	}
	v := ToValueArray(a)
	if GetProp(v, "pos") != float64(12) {
		t.Fatalf("ToValueArray did not share expando")
	}
	SetProp(v, "end", float64(34))
	if GetProp(a, "end") != float64(34) {
		t.Fatalf("shared expando write not visible on origin")
	}
	if ks := expandoKeys(a); !reflect.DeepEqual(ks, []string{"pos", "end"}) {
		t.Fatalf("expandoKeys = %v, want [pos end]", ks)
	}
}

func TestAnchoredLiteralPrefixAndToInt32(t *testing.T) {
	if p := anchoredLiteralPrefix("^#!([^\\r\\n]*)", ""); p != "#!" {
		t.Fatalf("prefix(^#!) = %q, want #!", p)
	}
	if p := anchoredLiteralPrefix("^foo|bar", ""); p != "" {
		t.Fatalf("prefix(^foo|bar) = %q, want empty", p)
	}
	if p := anchoredLiteralPrefix("^ab?", ""); p != "a" {
		t.Fatalf("prefix(^ab?) = %q, want a", p)
	}
	if p := anchoredLiteralPrefix("^a*", ""); p != "" {
		t.Fatalf("prefix(^a*) = %q, want empty", p)
	}
	if p := anchoredLiteralPrefix("^abc", "i"); p != "" {
		t.Fatalf("prefix(^abc/i) = %q, want empty", p)
	}
	if p := anchoredLiteralPrefix("^abc", "m"); p != "" {
		t.Fatalf("prefix(^abc/m) = %q, want empty", p)
	}
	re := NewRegExp("^#!([^\\r\\n]*)")
	if re.Exec("const x = 1;") != Null {
		t.Fatalf("expected Null for non-shebang")
	}
	if m, ok := re.Exec("#!/usr/bin/env node\nconst x = 1;").(*MatchArray); !ok || m.Items[0] != "#!/usr/bin/env node" {
		t.Fatalf("shebang match failed: %#v", m)
	}
	if ToInt32(42.9) != 42 || ToInt32(-42.9) != -42 || ToInt32(math.NaN()) != 0 || ToInt32(math.Inf(1)) != 0 || ToInt32(4294967297) != 1 {
		t.Fatalf("ToInt32 edge cases failed")
	}
}
