package rt

import "testing"

// An empty array's view converts back to the array itself, and === sees
// them as one array, as a non-empty array's view does.
func TestEmptyArrayViewIdentity(t *testing.T) {
	for _, a := range []*Array[string]{NewArray[string](), {Items: []string{}}} {
		v := ToValueArray(a)
		if back := AsArray[string](Value(v), func(x Value) string { return x.(string) }); back != a {
			t.Fatalf("AsArray(view of empty array) = %p, want the original %p", back, a)
		}
		if !SameArray(v, a) {
			t.Fatalf("SameArray(view of empty array, array) = false")
		}
	}
	empty := &Array[Value]{}
	if vals, ok := asArrayValues(empty); !ok || vals == nil {
		t.Fatalf("asArrayValues(empty *Array[Value]) = %v, %v; want a non-nil empty slice", vals, ok)
	}
}

func TestArrayExpandoGetProp(t *testing.T) {
	a := NewArray("a", "b")
	SetProp(a, "pos", 12.0)
	if got := GetProp(a, "pos"); got != 12.0 {
		t.Fatalf("GetProp(array, \"pos\") = %#v, want 12.0", got)
	}
	if got := GetProp(a, "1"); got != "b" {
		t.Fatalf("GetProp(array, \"1\") = %#v, want \"b\"", got)
	}
}
