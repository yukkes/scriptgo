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
