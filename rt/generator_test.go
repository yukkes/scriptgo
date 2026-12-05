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
