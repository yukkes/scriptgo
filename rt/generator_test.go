package rt

import "testing"

type testAsyncStream struct {
	vals []string
}

func (s *testAsyncStream) AsyncIterator() *AsyncGenerator[string] {
	return NewAsyncGenerator[string](func(yield func(string)) {
		for _, v := range s.vals {
			yield(v)
		}
	})
}

func TestAsAsyncGenerator(t *testing.T) {
	if g := AsAsyncGenerator[string](nil); g != nil {
		t.Fatalf("nil: got %v, want nil", g)
	}
	if g := AsAsyncGenerator[string](Undefined); g != nil {
		t.Fatalf("Undefined: got %v, want nil", g)
	}
	if g := AsAsyncGenerator[string](Null); g != nil {
		t.Fatalf("Null: got %v, want nil", g)
	}
	if g := AsAsyncGenerator[string]("not-iterable"); g != nil {
		t.Fatalf("string: got %v, want nil", g)
	}

	direct := NewAsyncGenerator[string](func(yield func(string)) { yield("a") })
	if got := AsAsyncGenerator[string](Value(direct)); got != direct {
		t.Fatalf("direct generator: got %p, want %p", got, direct)
	}

	stream := &testAsyncStream{vals: []string{"x", "y"}}
	got := AsAsyncGenerator[string](Value(stream))
	if got == nil {
		t.Fatal("asyncIterable: got nil")
	}
	if got.src != Value(stream) {
		t.Fatalf("asyncIterable: src = %v, want %v", got.src, stream)
	}
	var out []string
	p := RunAsyncVoid(func() {
		for {
			r := Await(got.Next())
			if r.Done {
				break
			}
			out = append(out, r.Value)
		}
	})
	loop.drain(nil)
	if p.state != promiseFulfilled {
		t.Fatalf("asyncIterable promise state = %v, reason = %v", p.state, p.reason)
	}
	if len(out) != 2 || out[0] != "x" || out[1] != "y" {
		t.Fatalf("asyncIterable yielded %v, want [x y]", out)
	}
}

func TestGeneratorReturnAndThrow(t *testing.T) {
	// Return while suspended with finally block
	fin := false
	g := NewGenerator[float64](func(yield func(float64)) {
		Try(func() {
			yield(1)
			yield(2)
		}, nil, func() {
			fin = true
		})
	})
	if r := g.Next(); r.Done || r.Value != 1 {
		t.Fatalf("next 1: got %+v", r)
	}
	r := g.Return(float64(9))
	if !fin {
		t.Fatal("finally did not run")
	}
	if !r.Done || r.GetValue() != float64(9) {
		t.Fatalf("return(9): got %+v, val=%v", r, r.GetValue())
	}
	if s := JSONStringify(r); s != `{"value":9,"done":true}` {
		t.Fatalf("JSON.stringify(return(9)) = %s", s)
	}
	r2 := g.Next()
	if !r2.Done || r2.GetValue() != Undefined {
		t.Fatalf("next after return: got %+v, val=%v", r2, r2.GetValue())
	}
	if s := JSONStringify(r2); s != `{"done":true}` {
		t.Fatalf("JSON.stringify(next after return) = %s", s)
	}
	if s := JSONStringify(g.Return(float64(5))); s != `{"value":5,"done":true}` {
		t.Fatalf("JSON.stringify(return(5) after done) = %s", s)
	}

	// Return when finally yields a value, then throw caught inside finally, then next completes return
	g2 := NewGenerator[float64](func(yield func(float64)) {
		Try(func() {
			yield(1)
		}, nil, func() {
			Try(func() {
				yield(2)
			}, func(e Value) {
				yield(3)
			}, nil)
		})
	})
	if r := g2.Next(); r.Done || r.Value != 1 {
		t.Fatalf("g2 next 1: %+v", r)
	}
	if r := g2.Return(float64(7)); r.Done || r.Value != 2 {
		t.Fatalf("g2 return(7): %+v", r)
	}
	if r := g2.Throw("boom"); r.Done || r.Value != 3 {
		t.Fatalf("g2 throw: %+v", r)
	}
	if r := g2.Next(); !r.Done || r.GetValue() != float64(7) {
		t.Fatalf("g2 final next: %+v, val=%v", r, r.GetValue())
	}

	// Throw before start
	started := false
	g3 := NewGenerator[float64](func(yield func(float64)) {
		started = true
		yield(1)
	})
	var caught Value
	Try(func() { g3.Throw("early") }, func(e Value) { caught = e }, nil)
	if started {
		t.Fatal("unstarted generator ran on throw")
	}
	if caught != "early" {
		t.Fatalf("caught = %v, want early", caught)
	}
	if r := g3.Next(); !r.Done {
		t.Fatalf("g3 next after early throw: %+v", r)
	}

	// AsyncGenerator return & throw
	p := RunAsyncVoid(func() {
		afin := false
		ag := NewAsyncGenerator[float64](func(yield func(float64)) {
			Try(func() {
				yield(1)
				yield(2)
			}, nil, func() {
				afin = true
			})
		})
		r := Await(ag.Next())
		if r.Done || r.Value != 1 {
			t.Fatalf("ag next 1: %+v", r)
		}
		rr := Await(ag.Return(float64(9)))
		if !afin || !rr.Done || JSONStringify(rr) != `{"value":9,"done":true}` {
			t.Fatalf("ag return(9): fin=%v rr=%+v json=%s", afin, rr, JSONStringify(rr))
		}
		rn := Await(ag.Next())
		if !rn.Done || JSONStringify(rn) != `{"done":true}` {
			t.Fatalf("ag next after return: %+v json=%s", rn, JSONStringify(rn))
		}

		ag2 := NewAsyncGenerator[float64](func(yield func(float64)) {
			Try(func() {
				yield(1)
			}, func(e Value) {
				yield(3)
			}, nil)
		})
		_ = Await(ag2.Next())
		rt2 := Await(ag2.Throw("aboom"))
		if rt2.Done || rt2.Value != 3 {
			t.Fatalf("ag2 throw: %+v", rt2)
		}
		if r := Await(ag2.Next()); !r.Done {
			t.Fatalf("ag2 next: %+v", r)
		}
	})
	loop.drain(nil)
	if p.state != promiseFulfilled {
		t.Fatalf("async test rejected: %v", p.reason)
	}
}
