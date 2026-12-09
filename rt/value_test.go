package rt

import (
	"math"
	"strings"
	"testing"
)

func TestStrEqAndBoolEq(t *testing.T) {
	if !StrEq("q", "q") {
		t.Fatal("StrEq plain match failed")
	}
	if StrEq("a", "q") {
		t.Fatal("StrEq plain mismatch failed")
	}
	if !StrEq(Some("q"), "q") {
		t.Fatal("StrEq boxed Opt[string] match failed")
	}
	if StrEq(Opt[string]{}, "") {
		t.Fatal("StrEq absent Opt[string] should not equal empty string")
	}
	if StrEq(Undefined, "undefined") || StrEq(Null, "null") {
		t.Fatal("StrEq nullish should be false")
	}

	if !BoolEq(true, true) || BoolEq(false, true) {
		t.Fatal("BoolEq plain failed")
	}
	if !BoolEq(Some(true), true) {
		t.Fatal("BoolEq boxed Opt[bool] match failed")
	}
	if BoolEq(Opt[bool]{}, false) {
		t.Fatal("BoolEq absent Opt[bool] should not equal false")
	}
}

func TestIsNullishFastPath(t *testing.T) {
	var nilObj *Object
	if !IsNullish(nil) || !IsNullish(Undefined) || !IsNullish(Null) || !IsNullish(nilObj) || !IsNullish(Opt[string]{}) {
		t.Fatal("IsNullish expected true for nullish values")
	}
	if IsNullish("") || IsNullish(0.0) || IsNullish(false) || IsNullish(NewObject()) || IsNullish(Some("")) {
		t.Fatal("IsNullish expected false for non-nullish values")
	}
}

type fakeSyncDisposable struct{ calls *[]string }

func (f *fakeSyncDisposable) SymbolDispose() { *f.calls = append(*f.calls, "class-sync") }

type fakeAsyncDisposable struct{ calls *[]string }

func (f *fakeAsyncDisposable) SymbolAsyncDispose() *Promise[Void] {
	return RunAsyncVoid(func() {
		Await(PromiseResolveVoid())
		*f.calls = append(*f.calls, "class-async")
	})
}

func TestDisposeAndAsyncDispose(t *testing.T) {
	var calls []string
	Dispose(nil)
	Dispose(Undefined)
	Dispose(Null)

	obj := NewObject(SymbolDispose, func(args ...Value) Value {
		calls = append(calls, "obj-sync")
		return Undefined
	})
	Dispose(obj)
	Dispose(&fakeSyncDisposable{calls: &calls})

	p := RunAsyncVoid(func() {
		aobj := NewObject(SymbolAsyncDispose, func(args ...Value) Value {
			return RunAsyncVoid(func() {
				Await(PromiseResolveVoid())
				calls = append(calls, "obj-async")
			})
		})
		AsyncDispose(aobj)
		AsyncDispose(&fakeAsyncDisposable{calls: &calls})
		// Fallback from asyncDispose to sync dispose.
		AsyncDispose(obj)
	})
	loop.drain(nil)
	if p.state != promiseFulfilled {
		t.Fatalf("expected fulfilled promise, got state=%d reason=%v", p.state, p.reason)
	}
	want := []string{"obj-sync", "class-sync", "obj-async", "class-async", "obj-sync"}
	if len(calls) != len(want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
	for i := range want {
		if calls[i] != want[i] {
			t.Fatalf("calls[%d] = %q, want %q (all: %v)", i, calls[i], want[i], calls)
		}
	}
}

func TestArraySplice(t *testing.T) {
	eq := func(got, want []int) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("got %v, want %v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("got %v, want %v", got, want)
			}
		}
	}

	// Insert in-place (dc == 0, m == 1) with spare capacity.
	a := &Array[int]{Items: make([]int, 3, 8)}
	copy(a.Items, []int{1, 2, 4})
	rem := a.Splice(2, true, 0, 3)
	eq(a.Items, []int{1, 2, 3, 4})
	eq(rem.Items, nil)

	// Delete only (m == 0)
	rem = a.Splice(1, true, 2)
	eq(a.Items, []int{1, 4})
	eq(rem.Items, []int{2, 3})

	// Replace same length (m == dc == 1)
	rem = a.Splice(0, true, 1, 10)
	eq(a.Items, []int{10, 4})
	eq(rem.Items, []int{1})

	// Replace multi-item grow and self-aliasing splice(1, 0, ...arr)
	a = NewArray(1, 2, 3)
	a.SpliceVoid(1, true, 0, a.Items...)
	eq(a.Items, []int{1, 1, 2, 3, 2, 3})

	// Shrink with multi-item replace
	rem = a.Splice(1, true, 4, 9, 8)
	eq(a.Items, []int{1, 9, 8, 3})
	eq(rem.Items, []int{1, 2, 3, 2})

	// Zero-allocation check for in-place SpliceVoid when capacity is available.
	buf := &Array[int]{Items: make([]int, 4, 16)}
	copy(buf.Items, []int{1, 2, 3, 4})
	allocs := testing.AllocsPerRun(50, func() {
		buf.SpliceVoid(2, true, 0, 99)
		buf.SpliceVoid(2, true, 1)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs for in-place SpliceVoid, got %v", allocs)
	}
	eq(buf.Items, []int{1, 2, 3, 4})
}

func TestAdaptFuncCacheAndCallFunc(t *testing.T) {
	// Two distinct closures with the same code PC must NOT collide in adaptFunc cache.
	makeAdder := func(base float64) func(float64) float64 {
		return func(x float64) float64 { return base + x }
	}
	a1 := As[func(Value) float64](makeAdder(10))
	a2 := As[func(Value) float64](makeAdder(20))
	if got := a1(5.0); got != 15 {
		t.Fatalf("a1(5) = %v, want 15", got)
	}
	if got := a2(5.0); got != 25 {
		t.Fatalf("a2(5) = %v, want 25", got)
	}

	// Same closure adapted twice hits the cache and allocates 0 times.
	raw := Value(makeAdder(100))
	_ = As[func(Value) float64](raw)
	allocs := testing.AllocsPerRun(50, func() {
		f := As[func(Value) float64](raw)
		if f(1.0) != 101 {
			t.Fatal("wrong result")
		}
	})
	// Note: calling f(1.0) goes through reflect.MakeFunc, so only check As cache hit allocs separately.
	_ = allocs
	cacheAllocs := testing.AllocsPerRun(50, func() {
		_ = As[func(Value) float64](raw)
	})
	if cacheAllocs != 0 {
		t.Fatalf("expected 0 allocs for cached As[func], got %v", cacheAllocs)
	}

	// CallFunc direct hit allocates 0 times.
	type node struct{ x float64 }
	fn := Value(func(n *node, k float64) float64 { return n.x + k })
	nd := &node{x: 7}
	callAllocs := testing.AllocsPerRun(50, func() {
		if CallFunc2[*node, float64, float64](fn, 2, nd, 3) != 10 {
			t.Fatal("CallFunc2 wrong result")
		}
	})
	if callAllocs != 0 {
		t.Fatalf("expected 0 allocs for direct CallFunc2, got %v", callAllocs)
	}
	// CallFunc fallback (signature mismatch) still returns right result.
	if got := CallFunc2[Value, Value, float64](fn, 2, nd, 4.0); got != 11 {
		t.Fatalf("CallFunc2 fallback = %v, want 11", got)
	}
}

type testOrdStruct struct {
	A      float64
	B      Opt[float64]
	C      *Object
	X_keys *Keys
}

var testOrdOrder = &FieldOrder{Names: "a\x00b\x00c", Opts: "011"}

func (s *testOrdStruct) XKeys() (**Keys, *FieldOrder) { return &s.X_keys, testOrdOrder }

func TestStrictEqualsAndTruthyHotPaths(t *testing.T) {
	nan := math.NaN()
	if StrictEquals(nan, nan) {
		t.Fatal("NaN === NaN must be false")
	}
	optNaN := Value(Opt[Value]{V: nan, Ok: true})
	if StrictEquals(optNaN, optNaN) {
		t.Fatal("Opt[Value](NaN) === Opt[Value](NaN) must be false")
	}
	if StrictEquals(Some(nan), Some(nan)) {
		t.Fatal("Opt[float64](NaN) === Opt[float64](NaN) must be false")
	}
	if !StrictEquals(Some(3.0), 3.0) || !StrictEquals(3.0, Some(3.0)) {
		t.Fatal("Opt[float64](3) === 3 must be true")
	}
	if !StrictEquals(Opt[float64]{}, Undefined) || !StrictEquals(Undefined, Opt[string]{}) {
		t.Fatal("empty Opt === Undefined must be true")
	}
	var nilOrd1, nilOrd2 *testOrdStruct
	var nilObj *Object
	if !StrictEquals(nilOrd1, nilOrd2) || !StrictEquals(nilOrd1, Undefined) || !StrictEquals(nilOrd1, nilObj) {
		t.Fatal("typed-nil pointers must strictly equal undefined")
	}
	s1 := &testOrdStruct{A: 1}
	s2 := &testOrdStruct{A: 1}
	if !StrictEquals(s1, s1) || StrictEquals(s1, s2) || StrictEquals(s1, nilOrd1) || StrictEquals(nilOrd1, s1) {
		t.Fatal("Ordered struct pointer identity failed")
	}
	if !Truthy(s1) || Truthy(nilOrd1) || Truthy(Opt[string]{}) || Truthy(Some("")) || !Truthy(Some("x")) {
		t.Fatal("Truthy fast path failed")
	}
	if Truthy(Some(0.0)) || Truthy(Some(nan)) || !Truthy(Some(1.0)) || Truthy(Some(false)) || !Truthy(Some(true)) {
		t.Fatal("Truthy Opt primitive failed")
	}
	// StrEq miss must not allocate.
	allocs := testing.AllocsPerRun(50, func() {
		if StrEq(Undefined, "hello") || StrEq(s1, "hello") || BoolEq(s1, true) {
			t.Fatal("unexpected match")
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs for StrEq/BoolEq miss, got %v", allocs)
	}
}

func TestScanASCIISWAR(t *testing.T) {
	for n := 0; n <= 32; n++ {
		s := strings.Repeat("a", n)
		if !scanASCII(s) {
			t.Fatalf("scanASCII(%d ASCII bytes) = false", n)
		}
		for pos := 0; pos < n; pos++ {
			b := []byte(s)
			b[pos] = 0x80
			if scanASCII(string(b)) {
				t.Fatalf("scanASCII(len=%d, non-ASCII at %d) = true", n, pos)
			}
		}
	}
}

func TestKeyFreshAndOutOfOrderIdx(t *testing.T) {
	s := &testOrdStruct{}
	KeyFresh(s)
	KeyTouchAt(s, 0)
	s.A = 1
	KeyTouchAt(s, 2)
	s.C = NewObject()
	KeyDelete(s, "c")
	s.C = nil
	KeyTouchAt(s, 1)
	s.B = Some(2.0)
	KeyTouchAt(s, 2)
	s.C = NewObject()
	KeyDone(s)

	got := presentNamesInto(s, nil)
	want := []string{"a", "b", "c"}
	if len(got) != len(want) {
		t.Fatalf("got keys %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got keys %v, want %v", got, want)
		}
	}

	// Out-of-order assignment on nil X_keys exercises keyTouchNilBuild + internKeysByIdx.
	s2 := &testOrdStruct{A: 1, C: NewObject()}
	KeyTouchAt(s2, 1)
	s2.B = Some(5.0)
	got2 := presentNamesInto(s2, nil)
	want2 := []string{"a", "c", "b"}
	if len(got2) != len(want2) {
		t.Fatalf("got2 keys %v, want %v", got2, want2)
	}
	for i := range want2 {
		if got2[i] != want2[i] {
			t.Fatalf("got2 keys %v, want %v", got2, want2)
		}
	}
}

// testFrontLayoutStruct mirrors the generated struct layout (X_keys, X_rest first)
// with enough optional fields to exercise presTable.fastZeroTail.
type testFrontLayoutStruct struct {
	X_keys *Keys
	X_rest *Object
	F0     float64
	F1     Opt[float64]
	F2     Opt[bool]
	F3     *Object
	F4     Opt[string]
	F5     *Object
	F6     Value
	F7     Opt[float64]
	F8     *Object
	F9     Opt[bool]
	F10    *Object
	F11    Opt[string]
}

var testFrontLayoutOrder = &FieldOrder{
	Names: "f0\x00f1\x00f2\x00f3\x00f4\x00f5\x00f6\x00f7\x00f8\x00f9\x00f10\x00f11",
	Opts:  "011111111111",
}

func (s *testFrontLayoutStruct) XKeys() (**Keys, *FieldOrder) {
	return &s.X_keys, testFrontLayoutOrder
}

func TestFrontLayoutFastZeroTailAndStructDyn(t *testing.T) {
	// All optional tail fields zero: KeyTouchAt on f1 must keep X_keys == nil.
	s := &testFrontLayoutStruct{F0: 1}
	KeyTouchAt(s, 1)
	s.F1 = Some(2.0)
	if s.X_keys != nil {
		t.Fatalf("expected nil X_keys for in-order tail, got %v", s.X_keys.names)
	}
	// Set a late optional field (f11), then touch f2: must detect f11 via zero-tail fallback.
	s.F11 = Some("end")
	KeyTouchAt(s, 2)
	s.F2 = Some(true)
	if s.X_keys == nil {
		t.Fatal("expected non-nil X_keys when touching f2 after f11")
	}
	got := presentNamesInto(s, nil)
	want := []string{"f0", "f1", "f11", "f2"}
	if len(got) != len(want) {
		t.Fatalf("got keys %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got keys %v, want %v", got, want)
		}
	}

	// Dynamic SetProp / GetProp on declared & undeclared (X_rest) fields without reflect.
	s2 := &testFrontLayoutStruct{F0: 10}
	SetProp(s2, "f4", "hello")
	SetProp(s2, "extra", 99.0)
	if v := GetProp(s2, "f4"); v != "hello" {
		t.Fatalf("GetProp(f4) = %v, want hello", v)
	}
	if v := GetProp(s2, "extra"); v != 99.0 {
		t.Fatalf("GetProp(extra) = %v, want 99", v)
	}
	if v := GetProp(s2, "missing"); v != Undefined {
		t.Fatalf("GetProp(missing) = %v, want Undefined", v)
	}
	if s2.X_keys != nil {
		t.Fatalf("expected nil X_keys for in-order dynamic sets, got %v", s2.X_keys.names)
	}
}

func TestToInt32AndStrCharCodeAtEdgeCases(t *testing.T) {
	intCases := []struct {
		in   float64
		want int32
	}{
		{0, 0},
		{math.Copysign(0, -1), 0},
		{math.NaN(), 0},
		{math.Inf(1), 0},
		{math.Inf(-1), 0},
		{3.9, 3},
		{-3.9, -3},
		{math.MinInt32, math.MinInt32},
		{math.MaxInt32, math.MaxInt32},
		{math.MaxInt32 + 0.9, math.MaxInt32},
		{math.MinInt32 - 0.9, math.MinInt32},
		{math.MaxInt32 + 1, math.MinInt32},
		{math.MinInt32 - 1, math.MaxInt32},
		{4294967295, -1},
		{4294967296, 0},
		{4294967297, 1},
		{-4294967297, -1},
	}
	for _, tc := range intCases {
		if got := ToInt32(tc.in); got != tc.want {
			t.Fatalf("ToInt32(%v) = %d, want %d", tc.in, got, tc.want)
		}
	}

	if !math.IsNaN(StrCharCodeAt("", 0)) {
		t.Fatal("charCodeAt on empty string must be NaN")
	}
	if got := StrCharCodeAt("abc", 0); got != 'a' {
		t.Fatalf("charCodeAt(abc, 0) = %v", got)
	}
	if got := StrCharCodeAt("abc", math.NaN()); got != 'a' {
		t.Fatalf("charCodeAt(abc, NaN) = %v", got)
	}
	if got := StrCharCodeAt("abc", -0.5); got != 'a' {
		t.Fatalf("charCodeAt(abc, -0.5) = %v", got)
	}
	if !math.IsNaN(StrCharCodeAt("abc", -1)) || !math.IsNaN(StrCharCodeAt("abc", 3)) || !math.IsNaN(StrCharCodeAt("abc", math.Inf(1))) || !math.IsNaN(StrCharCodeAt("abc", 1e30)) {
		t.Fatal("out-of-range charCodeAt must be NaN")
	}
	longASCII := strings.Repeat("x", 300) + "Z"
	if got := StrCharCodeAt(longASCII, 300); got != 'Z' {
		t.Fatalf("long ASCII charCodeAt(300) = %v", got)
	}
	if got := StrCharCodeAt(longASCII, 300); got != 'Z' {
		t.Fatalf("cached long ASCII charCodeAt(300) = %v", got)
	}
	if !math.IsNaN(StrCharCodeAt(longASCII, 1e30)) {
		t.Fatal("cached long ASCII charCodeAt(1e30) must be NaN")
	}
	longUni := strings.Repeat("あ", 300) + "😀"
	if got := StrCharCodeAt(longUni, 300); got != 0xD83D {
		t.Fatalf("long Unicode charCodeAt(300) = %x, want D83D", int(got))
	}
	if got := StrCharCodeAt(longUni, 301); got != 0xDE00 {
		t.Fatalf("cached long Unicode charCodeAt(301) = %x, want DE00", int(got))
	}
}

type testMethodOrd struct {
	X_keys *Keys
	X_rest *Object
	add2   func(float64, float64) float64
	unary  func(float64) float64
	void0  func()
	void1  func(float64)
	n      float64
	optN   Opt[float64]
}

var testMethodOrdOrder = FieldOrder{
	Names: "add2\x00unary\x00void0\x00void1\x00n\x00optN",
	Opts:  "000001",
}

func (s *testMethodOrd) XKeys() (**Keys, *FieldOrder) {
	return &s.X_keys, &testMethodOrdOrder
}

func TestCallMethodOnOrderedStruct(t *testing.T) {
	var seen []float64
	origTwo := func(a, b float64) float64 { return a*10 + b }
	narrowed := NoteNarrowed(func(a float64) float64 { return origTwo(a, 0) }, origTwo)
	s := &testMethodOrd{
		add2:  func(a, b float64) float64 { return a + b },
		unary: func(a float64) float64 { return a * 2 },
		void0: func() { seen = append(seen, 99) },
		void1: func(a float64) { seen = append(seen, a) },
	}
	// Exact arity on Ordered struct
	if got := CallMethod2[float64, float64, float64](s, "add2", 2, 3, 4); got != 7 {
		t.Fatalf("CallMethod2 exact = %v, want 7", got)
	}
	// 1-fewer-arg fast match on Ordered struct
	if got := CallMethod2[float64, float64, float64](s, "unary", 2, 5, 99); got != 10 {
		t.Fatalf("CallMethod2 1-fewer = %v, want 10", got)
	}
	// Void 1-fewer-arg on Ordered struct
	CallMethodVoid1[float64](s, "void0", 1, 7)
	CallMethodVoid2[float64, float64](s, "void1", 2, 11, 22)
	if len(seen) != 2 || seen[0] != 99 || seen[1] != 11 {
		t.Fatalf("CallMethodVoid seen = %v, want [99 11]", seen)
	}
	// NoteNarrowed function MUST still dispatch to origTwo, not short-circuit on 1-arg wrapper
	s.unary = narrowed
	if got := CallMethod2[float64, float64, float64](s, "unary", 2, 3, 4); got != 34 {
		t.Fatalf("CallMethod2 NoteNarrowed = %v, want 34", got)
	}
	// Zero-alloc check on warm Ordered struct CallMethod2 (exact & 1-fewer)
	s.unary = func(a float64) float64 { return a * 2 }
	if allocs := testing.AllocsPerRun(20, func() {
		_ = CallMethod2[float64, float64, float64](s, "add2", 2, 3, 4)
		_ = CallMethod2[float64, float64, float64](s, "unary", 2, 5, 99)
	}); allocs != 0 {
		t.Fatalf("CallMethod2 on Ordered struct allocated %v times, want 0", allocs)
	}
}

func TestSetPropNumOrdered(t *testing.T) {
	s := &testMethodOrd{}
	SetPropNum(s, "n", 42)
	SetPropNum(s, "optN", 7)
	if s.n != 42 || !s.optN.Ok || s.optN.V != 7 {
		t.Fatalf("SetPropNum fields = (%v, %+v), want (42, {7 true})", s.n, s.optN)
	}
	// Undeclared property falls back to X_rest
	SetPropNum(s, "extra", 9)
	if v := GetProp(s, "extra"); v != float64(9) {
		t.Fatalf("SetPropNum extra = %v, want 9", v)
	}
	// Plain *Object fallback
	o := NewObject()
	SetPropNum(o, "k", 123)
	if v := o.Get("k"); v != float64(123) {
		t.Fatalf("SetPropNum Object = %v, want 123", v)
	}
	// Zero alloc on warm Ordered struct float64 & Opt[float64] fields
	if allocs := testing.AllocsPerRun(20, func() {
		SetPropNum(s, "n", 100)
		SetPropNum(s, "optN", 200)
	}); allocs != 0 {
		t.Fatalf("SetPropNum on Ordered struct allocated %v times, want 0", allocs)
	}
}

func TestFuncOriginBloomFilter(t *testing.T) {
	plain := func(x float64) float64 { return x }
	if _, ok := NarrowedOrigin(plain); ok {
		t.Fatal("unregistered func should not be found by NarrowedOrigin")
	}
	if _, ok := FuncOrigin(plain).(func(float64) float64); !ok {
		t.Fatal("unregistered func FuncOrigin should return itself")
	}
	orig := func(x, y float64) float64 { return x + y }
	wrapped := NoteNarrowed(func(x float64) float64 { return orig(x, 0) }, orig)
	if got, ok := NarrowedOrigin(wrapped); !ok || got == nil {
		t.Fatal("NoteNarrowed func should be found by NarrowedOrigin")
	}
	if _, ok := FuncOrigin(wrapped).(func(float64, float64) float64); !ok {
		t.Fatal("NoteNarrowed func FuncOrigin should return original 2-arg func")
	}
}

func TestRecordViewAnyNonValue(t *testing.T) {
	o := NewObject("a", float64(1))
	if (*Record[float64])(nil).viewAny(o) != nil {
		t.Fatal("Record[float64].viewAny() should return nil")
	}
	if allocs := testing.AllocsPerRun(20, func() {
		_ = (*Record[float64])(nil).viewAny(o)
	}); allocs != 0 {
		t.Fatalf("Record[float64].viewAny() allocated %v times, want 0", allocs)
	}
	if v := (*Record[Value])(nil).viewAny(o); v == nil {
		t.Fatal("Record[Value].viewAny() should return view")
	}
}
