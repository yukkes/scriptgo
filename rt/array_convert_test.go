package rt

import "testing"

type convS struct{ A float64 }

func TestAsArrayOtherElementType(t *testing.T) {
	a := NewArray[*convS](&convS{1}, &convS{2})
	r := As[*Array[Value]](a)
	if r == nil || r.Length() != 2 {
		t.Fatalf("got %v", r)
	}
	if r.Items[1].(*convS).A != 2 {
		t.Fatal("elem")
	}
}
