package rt

import "testing"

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
