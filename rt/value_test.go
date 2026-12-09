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
