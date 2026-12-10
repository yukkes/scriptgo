package rt

import (
	"math"
	"reflect"
	"strings"
	"testing"
	"unsafe"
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

func TestCtorFuncAndConstructN(t *testing.T) {
	cf := &CtorFunc{
		CallFn: func(this Value, args ...Value) Value {
			if IsNewTarget(this) {
				return &testMethodOrd{n: ToNumber(ArgAt(args, 0)), optN: Some(ToNumber(ArgAt(args, 1)))}
			}
			s := AsStruct[*testMethodOrd](this)
			s.n = ToNumber(ArgAt(args, 0))
			return Undefined
		},
		New: func(a, b float64) *testMethodOrd {
			return &testMethodOrd{n: a, optN: Some(b)}
		},
	}
	if TypeOf(cf) != "function" {
		t.Fatalf("TypeOf(*CtorFunc) = %q, want function", TypeOf(cf))
	}
	if FuncLength(cf) != 2 {
		t.Fatalf("FuncLength(*CtorFunc) = %v, want 2", FuncLength(cf))
	}
	got := Construct2[float64, float64, *testMethodOrd](cf, 10, 20)
	if got.n != 10 || !got.optN.Ok || got.optN.V != 20 {
		t.Fatalf("Construct2 = (%v, %+v), want (10, {20 true})", got.n, got.optN)
	}
	// .call(obj, 99) via funcMethod
	CallMethod(cf, "call", got, float64(99))
	if got.n != 99 {
		t.Fatalf("cf.call set n = %v, want 99", got.n)
	}
	// Fallback from empty DynamicClass -> Ordered struct (required float64 field n becomes NaN from Undefined)
	dc := NewDynamicClass(func(...Value) Value { return NewObject() })
	got2 := Construct0[*testMethodOrd](dc)
	if got2 == nil || !math.IsNaN(got2.n) || got2.optN.Ok {
		t.Fatalf("Construct0 DynamicClass->Ordered = %+v", got2)
	}
	// Construct2 fast path should allocate only the returned struct (1 alloc, no []Value slice)
	if allocs := testing.AllocsPerRun(20, func() {
		_ = Construct2[float64, float64, *testMethodOrd](cf, 10, 20)
	}); allocs != 1 {
		t.Fatalf("Construct2 fast path allocated %v times, want 1", allocs)
	}
}

func TestArrayViewZeroAlloc(t *testing.T) {
	orig := NewArray(&testMethodOrd{n: 1}, &testMethodOrd{n: 2})
	view := ToValueArray(orig)
	back := AsArray(view, AsStruct[*testMethodOrd])
	if back != orig {
		t.Fatal("AsArray round-trip did not return original array")
	}
	if !SameArray(orig, view) {
		t.Fatal("SameArray(orig, view) = false, want true")
	}
	if allocs := testing.AllocsPerRun(20, func() {
		if AsArray(view, AsStruct[*testMethodOrd]) != orig {
			t.Fatal("round-trip mismatch")
		}
		if !SameArray(orig, view) {
			t.Fatal("SameArray mismatch")
		}
	}); allocs != 0 {
		t.Fatalf("AsArray/SameArray view round-trip allocated %v times, want 0", allocs)
	}
	nums := NewArray(float64(1), float64(2), float64(3))
	if s := arrayJoinDyn(nums, "-"); s != "1-2-3" {
		t.Fatalf("arrayJoinDyn = %q, want 1-2-3", s)
	}
}

func TestAdaptCache8Slots(t *testing.T) {
	var cache AdaptCache
	fns := [8]func(float64) float64{
		func(x float64) float64 { return x + 1 },
		func(x float64) float64 { return x + 2 },
		func(x float64) float64 { return x + 3 },
		func(x float64) float64 { return x + 4 },
		func(x float64) float64 { return x + 5 },
		func(x float64) float64 { return x + 6 },
		func(x float64) float64 { return x + 7 },
		func(x float64) float64 { return x + 8 },
	}
	mk := func(f func(float64) float64) func(Value) Value {
		return func(v Value) Value { return BoxNum(f(ToNumber(v))) }
	}
	// Warm up 8 slots
	for _, f := range fns {
		_ = Adapt(&cache, f, mk)
	}
	// All 8 alternating functions must now hit the cache with 0 allocs
	if allocs := testing.AllocsPerRun(20, func() {
		for _, f := range fns {
			_ = Adapt(&cache, f, mk)
		}
	}); allocs != 0 {
		t.Fatalf("Adapt 8-slot cache allocated %v times, want 0", allocs)
	}
}

func TestAsStructFromObjectAndObjectLayout(t *testing.T) {
	if sz := unsafe.Sizeof(Object{}); sz > 176 {
		t.Fatalf("sizeof(Object) = %d, want <= 176", sz)
	}
	o := NewObject("optN", float64(7), "n", float64(3), "extra", "hi")
	s := AsStruct[*testMethodOrd](o)
	if s.n != 3 || !s.optN.Ok || s.optN.V != 7 || GetProp(s, "extra") != "hi" {
		t.Fatalf("AsStruct from Object = (%v, %+v, %v)", s.n, s.optN, GetProp(s, "extra"))
	}
	ks := ObjectKeysAny(s)
	if len(ks) < 3 || ks[0] != "optN" || ks[1] != "n" || ks[2] != "extra" {
		t.Fatalf("AsStruct key order = %v, want prefix [optN n extra]", ks)
	}
	// Symbol properties on lazy-allocated syms pointer
	sym := NewSymbol("k")
	o.SymSet(sym, "val")
	if v, ok := o.SymGet(sym); !ok || v != "val" {
		t.Fatalf("SymGet = (%v, %v), want (val, true)", v, ok)
	}
}

func TestNumberToStringCache(t *testing.T) {
	cases := []struct {
		in   float64
		want string
	}{
		{0, "0"},
		{math.Copysign(0, -1), "0"},
		{1, "1"},
		{127, "127"},
		{128, "128"},
		{12345, "12345"},
		{32767, "32767"},
		{32768, "32768"},
		{-42, "-42"},
		{1.5, "1.5"},
		{math.NaN(), "NaN"},
		{math.Inf(1), "Infinity"},
		{math.Inf(-1), "-Infinity"},
	}
	for _, tc := range cases {
		if got := NumberToString(tc.in); got != tc.want {
			t.Fatalf("NumberToString(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
	// Warm page for 12345 and verify 0 allocs on repeated calls.
	_ = NumberToString(12345)
	if allocs := testing.AllocsPerRun(50, func() {
		if s := NumberToString(12345); s != "12345" {
			t.Fatal(s)
		}
	}); allocs != 0 {
		t.Fatalf("NumberToString(12345) allocated %v times, want 0", allocs)
	}
}

func TestFieldOrderLookupIdx(t *testing.T) {
	fo := NewFieldOrder("kind", "pos", "end", "flags", "escapedName")
	// Heap-allocated string copy to verify content comparison, not pointer identity.
	heapKey := string([]byte{'f', 'l', 'a', 'g', 's'})
	heapMiss := string([]byte{'n', 'o', 'p', 'e'})
	if i, ok := fo.lookupIdx(heapKey); !ok || i != 3 {
		t.Fatalf("lookupIdx(flags) = (%d, %v), want (3, true)", i, ok)
	}
	if _, ok := fo.lookupIdx(heapMiss); ok {
		t.Fatal("lookupIdx(nope) = true, want false")
	}
	if allocs := testing.AllocsPerRun(50, func() {
		if i, ok := fo.lookupIdx(heapKey); !ok || i != 3 {
			t.Fatal("mismatch")
		}
		if _, ok := fo.lookupIdx(heapMiss); ok {
			t.Fatal("unexpected hit")
		}
	}); allocs != 0 {
		t.Fatalf("FieldOrder.lookupIdx allocated %v times, want 0", allocs)
	}
}

func TestOrderedMapOptString(t *testing.T) {
	m := NewMap[Opt[string], *testMethodOrd]()
	v1 := &testMethodOrd{n: 1}
	v2 := &testMethodOrd{n: 2}
	v3 := &testMethodOrd{n: 3}
	v4 := &testMethodOrd{n: 4}
	v5 := &testMethodOrd{n: 5}
	for i, v := range []*testMethodOrd{v1, v2, v3, v4, v5} {
		m.Set(Some(string(rune('a'+i))), v)
	}
	if m.strIndex == nil || m.index != nil {
		t.Fatalf("expected strIndex fast path for Opt[string] keys (strIndex=%v, index=%v)", m.strIndex != nil, m.index != nil)
	}
	// Dynamic lookup with plain string must find Opt[string] key.
	if got := CallMethod(m, "get", "c"); got != v3 {
		t.Fatalf("dynamic get(\"c\") = %v, want v3", got)
	}
	// ConvertMap view as OrderedMap[string, *testMethodOrd] shares storage cleanly.
	strView := ConvertMap(m, func(o Opt[string]) string { return o.V }, func(x *testMethodOrd) *testMethodOrd { return x })
	if got := strView.Get("e"); got != v5 {
		t.Fatalf("strView.Get(\"e\") = %v, want v5", got)
	}
	keyC := Some("c")
	if allocs := testing.AllocsPerRun(50, func() {
		if m.Get(keyC) != v3 || !m.Has(keyC) {
			t.Fatal("lookup mismatch")
		}
		m.Set(keyC, v3)
		var count int
		m.Entries(func(k Opt[string], v *testMethodOrd) bool {
			if k.Ok && v != nil {
				count++
			}
			return true
		})
		if count != 5 {
			t.Fatal("entries count mismatch")
		}
	}); allocs != 0 {
		t.Fatalf("OrderedMap[Opt[string], *T] hot ops allocated %v times, want 0", allocs)
	}
	// Absent Opt[string]{} maps to JS undefined key.
	vU := &testMethodOrd{n: 99}
	m.Set(Opt[string]{}, vU)
	if !m.Has(Opt[string]{}) || m.Get(Opt[string]{}) != vU {
		t.Fatal("Opt[string]{} undefined key failed")
	}
	if got := CallMethod(m, "get", Undefined); got != vU {
		t.Fatalf("dynamic get(undefined) = %v, want vU", got)
	}
	if !m.Delete(keyC) || m.Has(keyC) {
		t.Fatal("Delete(Some(\"c\")) failed")
	}
	if !m.Delete(Opt[string]{}) || m.Has(Opt[string]{}) {
		t.Fatal("Delete(Opt[string]{}) failed")
	}
	// Inserting fresh string keys into an inline-capacity map must not box keys.
	var small OrderedMap[string, *testMethodOrd]
	if allocs := testing.AllocsPerRun(50, func() {
		small.Clear()
		small.Set("k1", v1)
		small.Set("k2", v2)
		small.Set("k3", v3)
		if small.Get("k2") != v2 {
			t.Fatal("small map mismatch")
		}
	}); allocs != 0 {
		t.Fatalf("small OrderedMap string Set/Get allocated %v times, want 0", allocs)
	}
}

func TestToReflectZeroAlloc(t *testing.T) {
	fn := func(a Value, b Opt[bool], c *testMethodOrd) Value {
		if b.Ok && b.V && c != nil {
			return a
		}
		return Undefined
	}
	obj := &testMethodOrd{n: 42}
	res := CallDynamic(fn, "ok", true, obj)
	if res != "ok" {
		t.Fatalf("CallDynamic = %v, want ok", res)
	}
	// Adapted MakeFunc returning Value from concrete string via toReflect.
	adapted := adaptFunc(func(x Value) Value { return x }, reflect.TypeOf((func(Value) Value)(nil)))
	out := adapted.Call([]reflect.Value{toReflect("hi", valueType)})
	if len(out) != 1 || out[0].Interface() != "hi" {
		t.Fatalf("adapted call = %v, want [hi]", out)
	}
	if allocs := testing.AllocsPerRun(50, func() {
		_ = toReflect(Undefined, valueType)
		_ = toReflect(Null, valueType)
		_ = toReflect(true, boolType)
		_ = toReflect(true, optBoolType)
		_ = toReflect(obj, valueType)
	}); allocs != 0 {
		t.Fatalf("toReflect fast paths allocated %v times, want 0", allocs)
	}
}

func TestBoxNumCache(t *testing.T) {
	if !math.Signbit(BoxNum(math.Copysign(0, -1)).(float64)) {
		t.Fatal("BoxNum(-0.0) lost negative zero signbit")
	}
	for _, x := range []float64{-1, 0, 1, 1024, 1025, 12345, 65535, 1 << 20, 1 << 30, 1.5} {
		got, ok := BoxNum(x).(float64)
		if !ok || got != x {
			t.Fatalf("BoxNum(%v) = %v (%T), want %v", x, got, got, x)
		}
	}
	// Warm pages for 12345 and 65535.
	_ = BoxNum(12345)
	_ = BoxNum(65535)
	if allocs := testing.AllocsPerRun(50, func() {
		_ = BoxNum(-1)
		_ = BoxNum(0)
		_ = BoxNum(1024)
		_ = BoxNum(12345)
		_ = BoxNum(65535)
		_ = BoxNum(1 << 20)
		_ = BoxNum(1 << 30)
	}); allocs != 0 {
		t.Fatalf("BoxNum cached ints/flags allocated %v times, want 0", allocs)
	}
}

func TestArrayIndexOfIncludesZeroAlloc(t *testing.T) {
	sa := NewArray("a", "b", "c", "d")
	if sa.IndexOf("c") != 2 || sa.IndexOf("z") != -1 || !sa.Includes("b") || sa.Includes("z") {
		t.Fatal("Array[string] IndexOf/Includes mismatch")
	}
	arrayDeleteIndex(sa, 1)
	if sa.IndexOf("b") != -1 || sa.Includes("b") || sa.IndexOf("c") != 2 {
		t.Fatal("Array[string] with hole mismatch")
	}

	na := NewArray(1.0, math.Copysign(0, -1), math.NaN(), 4.0)
	if na.IndexOf(0) != 1 || na.IndexOf(math.NaN()) != -1 || !na.Includes(math.NaN()) || !na.Includes(0) {
		t.Fatal("Array[float64] IndexOf/Includes mismatch")
	}
	arrayDeleteIndex(na, 2)
	if na.Includes(math.NaN()) {
		t.Fatal("Array[float64] deleted NaN should not match")
	}

	oa := NewArray(Some("x"), Opt[string]{}, Some("y"))
	if oa.IndexOf(Opt[string]{}) != 1 || !oa.Includes(Opt[string]{}) || oa.IndexOf(Some("y")) != 2 {
		t.Fatal("Array[Opt[string]] IndexOf/Includes mismatch")
	}
	arrayDeleteIndex(oa, 1)
	if oa.IndexOf(Opt[string]{}) != -1 || !oa.Includes(Opt[string]{}) {
		t.Fatal("Array[Opt[string]] hole semantics mismatch")
	}

	// Array[Value] holding string/float64/NaN must use the Value path cleanly without unsafe aliasing.
	va := NewArray[Value]("foo", float64(42), math.NaN(), true)
	if va.IndexOf("foo") != 0 || va.IndexOf(float64(42)) != 1 || va.IndexOf(math.NaN()) != -1 || !va.Includes(math.NaN()) || !va.Includes("foo") {
		t.Fatal("Array[Value] IndexOf/Includes mismatch")
	}
	arrayDeleteIndex(va, 0)
	if va.IndexOf("foo") != -1 || !va.Includes(Undefined) {
		t.Fatal("Array[Value] hole semantics mismatch")
	}

	saDense := NewArray("alpha", "beta", "gamma", "delta")
	naDense := NewArray(1.0, 2.0, 3.0, 4.0)
	oaDense := NewArray(Some("a"), Some("b"), Some("c"))
	if allocs := testing.AllocsPerRun(50, func() {
		if saDense.IndexOf("delta") != 3 || !saDense.Includes("gamma") {
			t.Fatal("string mismatch")
		}
		if naDense.IndexOf(4.0) != 3 || !naDense.Includes(2.0) {
			t.Fatal("float64 mismatch")
		}
		if oaDense.IndexOf(Some("c")) != 2 || !oaDense.Includes(Some("b")) {
			t.Fatal("Opt[string] mismatch")
		}
	}); allocs != 0 {
		t.Fatalf("Array typed IndexOf/Includes allocated %v times, want 0", allocs)
	}
}

func TestGetSetIndexStr(t *testing.T) {
	o := NewObject()
	SetIndexStr(o, "a", "hello")
	if got := GetIndexStr(o, "a"); got != "hello" {
		t.Fatalf("GetIndexStr(o, \"a\") = %v, want hello", got)
	}
	arr := NewArray("x", "y")
	if got := GetIndexStr(arr, "1"); got != "y" {
		t.Fatalf("GetIndexStr(arr, \"1\") = %v, want y", got)
	}
	SetIndexStr(arr, "0", "z")
	if arr.At(0) != "z" {
		t.Fatalf("SetIndexStr(arr, \"0\", \"z\") got %q", arr.At(0))
	}
	if allocs := testing.AllocsPerRun(50, func() {
		SetIndexStr(o, "a", "hello")
		if GetIndexStr(o, "a") != "hello" {
			t.Fatal("mismatch")
		}
	}); allocs != 0 {
		t.Fatalf("GetIndexStr/SetIndexStr on *Object allocated %v times, want 0", allocs)
	}
}

func TestCallMethodGenericFuncZeroAlloc(t *testing.T) {
	o := NewObject()
	o.Put("id", func(v Value) Value { return v })
	o.Put("first", func(a, _ Value) Value { return a })
	node := &testMethodOrd{n: 7}
	if got := CallMethod1[*testMethodOrd, *testMethodOrd](o, "id", 1, node); got != node {
		t.Fatalf("CallMethod1 id = %v, want node", got)
	}
	if got := CallMethod2[*testMethodOrd, float64, *testMethodOrd](o, "first", 2, node, 1.0); got != node {
		t.Fatalf("CallMethod2 first = %v, want node", got)
	}
	if got := CallMethod2[*testMethodOrd, float64, *testMethodOrd](o, "id", 2, node, 1.0); got != node {
		t.Fatalf("CallMethod2 id (1-arg generic) = %v, want node", got)
	}
	if allocs := testing.AllocsPerRun(50, func() {
		if CallMethod1[*testMethodOrd, *testMethodOrd](o, "id", 1, node) != node {
			t.Fatal("id mismatch")
		}
		if CallMethod2[*testMethodOrd, float64, *testMethodOrd](o, "first", 2, node, 1.0) != node {
			t.Fatal("first mismatch")
		}
		if CallMethod2[*testMethodOrd, float64, *testMethodOrd](o, "id", 2, node, 1.0) != node {
			t.Fatal("id2 mismatch")
		}
	}); allocs != 0 {
		t.Fatalf("CallMethod1/2 generic func(Value) Value allocated %v times, want 0", allocs)
	}
}

type testSkip64Struct struct {
	X_keys *Keys
	X_rest *Object
	Req    float64
	F01, F02, F03, F04, F05, F06, F07, F08 *Object
	F09, F10, F11, F12, F13, F14, F15, F16 *Object
	F17, F18, F19, F20, F21, F22, F23, F24 *Object
}

var testSkip64Order = &FieldOrder{
	Names: "req\x00f01\x00f02\x00f03\x00f04\x00f05\x00f06\x00f07\x00f08\x00f09\x00f10\x00f11\x00f12\x00f13\x00f14\x00f15\x00f16\x00f17\x00f18\x00f19\x00f20\x00f21\x00f22\x00f23\x00f24",
	Opts:  "0111111111111111111111111",
}

func (s *testSkip64Struct) XKeys() (**Keys, *FieldOrder) { return &s.X_keys, testSkip64Order }

func TestPresTableSkip64(t *testing.T) {
	mark := NewObject()
	s := &testSkip64Struct{Req: 1, F10: mark, F23: mark}
	// First presentKeys initializes presTable; second call exercises skip64 in appendPresent.
	_ = presentKeys(s)
	keys := presentKeys(s)
	want := []string{"req", "f10", "f23"}
	if len(keys) != len(want) {
		t.Fatalf("presentKeys = %v, want %v", keys, want)
	}
	for i := range want {
		if keys[i] != want[i] {
			t.Fatalf("presentKeys[%d] = %q, want %q", i, keys[i], want[i])
		}
	}
	if pt := testSkip64Order.pres.Load(); pt == nil || pt.skip64 == nil {
		t.Fatalf("expected skip64 table to be built for testSkip64Struct")
	}
	// Trigger keyTouchNilBuild (exercises appendPresentIdxs with skip64): set F02 after F20 is already present.
	s2 := &testSkip64Struct{Req: 2, F20: mark}
	KeyTouchAt(s2, 2)
	s2.F02 = mark
	keys2 := presentKeys(s2)
	want2 := []string{"req", "f20", "f02"}
	if len(keys2) != len(want2) {
		t.Fatalf("presentKeys after KeyTouchAt = %v, want %v", keys2, want2)
	}
	for i := range want2 {
		if keys2[i] != want2[i] {
			t.Fatalf("presentKeys2[%d] = %q, want %q", i, keys2[i], want2[i])
		}
	}
}

type testReorderedHiStruct struct {
	X_keys *Keys
	X_rest *Object
	// Pointer-first Go layout vs JS order: [reqNum(0), ptrA(1), optNum(2), ptrB(3), optFlag(4)]
	PtrA    *Object
	PtrB    *Object
	ReqNum  float64
	OptNum  Opt[float64]
	OptFlag Opt[bool]
	X_hi    uint16
}

var testReorderedHiOrder = &FieldOrder{
	Names: "reqNum\x00ptrA\x00optNum\x00ptrB\x00optFlag",
	Opts:  "01111",
	GoIdx: []uint16{2, 0, 3, 1, 4},
}

func (s *testReorderedHiStruct) XKeys() (**Keys, *FieldOrder) {
	return &s.X_keys, testReorderedHiOrder
}

func TestReorderedGoIdxAndKeyTouchHi(t *testing.T) {
	mark := NewObject()
	s := &testReorderedHiStruct{ReqNum: 7}
	// In-order optional writes hit KeyTouchHi fast path with 0 allocs and leave X_keys == nil.
	KeyTouchHi(&s.X_keys, &s.X_hi, s.X_rest, s, 1, 0)
	s.PtrA = mark
	KeyTouchHi(&s.X_keys, &s.X_hi, s.X_rest, s, 3, 0)
	s.PtrB = mark
	if s.X_keys != nil || s.X_hi != 3 {
		t.Fatalf("in-order KeyTouchHi: X_keys=%v X_hi=%d, want nil, 3", s.X_keys, s.X_hi)
	}
	if ks := presentKeys(s); len(ks) != 3 || ks[0] != "reqNum" || ks[1] != "ptrA" || ks[2] != "ptrB" {
		t.Fatalf("in-order presentKeys = %v, want [reqNum ptrA ptrB]", ks)
	}
	// Out-of-order write (optNum idx=2 < X_hi=3) materializes X_keys with exact JS order.
	KeyTouchHi(&s.X_keys, &s.X_hi, s.X_rest, s, 2, 0)
	s.OptNum = Some(42.0)
	if ks := presentKeys(s); len(ks) != 4 || ks[0] != "reqNum" || ks[1] != "ptrA" || ks[2] != "ptrB" || ks[3] != "optNum" {
		t.Fatalf("out-of-order presentKeys = %v, want [reqNum ptrA ptrB optNum]", ks)
	}
	// Dynamic struct get/set respects GoIdx.
	if got := GetProp(s, "optNum"); got != 42.0 {
		t.Fatalf("GetProp(optNum) = %v, want 42", got)
	}
	SetProp(s, "optFlag", true)
	if !s.OptFlag.Ok || !s.OptFlag.V {
		t.Fatalf("SetProp(optFlag) failed: %+v", s.OptFlag)
	}
	// structFromObjectReflect respects GoIdx and initializes X_hi cleanly.
	o := NewObject("reqNum", 9.0, "ptrB", mark)
	conv := AsStruct[*testReorderedHiStruct](o)
	if conv.ReqNum != 9.0 || conv.PtrB != mark || conv.X_hi != 3 {
		t.Fatalf("AsStruct reordered = %+v", conv)
	}
	// Fast path must allocate 0 times.
	s2 := &testReorderedHiStruct{ReqNum: 1}
	if allocs := testing.AllocsPerRun(50, func() {
		s2.X_hi = 0
		s2.PtrA = nil
		s2.OptNum = Opt[float64]{}
		KeyTouchHi(&s2.X_keys, &s2.X_hi, s2.X_rest, s2, 1, 0)
		s2.PtrA = mark
		KeyTouchHi(&s2.X_keys, &s2.X_hi, s2.X_rest, s2, 2, 0)
		s2.OptNum = Some(3.0)
	}); allocs != 0 {
		t.Fatalf("KeyTouchHi fast path allocated %v times, want 0", allocs)
	}
}
