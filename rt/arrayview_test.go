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
