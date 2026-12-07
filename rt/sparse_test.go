package rt

import (
	"runtime"
	"testing"
)

type sparseItem struct{ n int }

func TestSparseArray(t *testing.T) {
	a := NewArray[*sparseItem]()
	for _, id := range []float64{500000, 3, 250000, 999999} {
		a.Set(id, &sparseItem{int(id)})
	}
	if a.sparse == nil || len(a.Items) != 0 {
		t.Fatalf("want sparse with empty prefix, got sparse=%v prefix=%d", a.sparse != nil, len(a.Items))
	}
	if a.Length() != 1000000 {
		t.Fatalf("length %v", a.Length())
	}
	if a.At(250000).n != 250000 || a.At(3).n != 3 || a.At(4) != nil || a.At(2000000) != nil {
		t.Fatal("At")
	}
	if a.AtValue(5) != Undefined || a.AtOpt(5).Ok || !a.AtOpt(3).Ok || ArrayElem(a, 6) != Undefined {
		t.Fatal("holes read as undefined")
	}
	// Dynamic reads see the same array.
	if arrayLenDyn(a) != 1000000 || GetIndex(a, 999999.0).(*sparseItem).n != 999999 {
		t.Fatal("dynamic read")
	}
	// Anything else makes it dense first.
	a.Push(&sparseItem{-1})
	if a.sparse != nil || len(a.Items) != 1000001 || a.Items[500000].n != 500000 || a.Items[1000000].n != -1 {
		t.Fatal("push after sparse")
	}
}

func TestSparseArrayFillsIn(t *testing.T) {
	a := NewArray[float64]()
	for i := 4000; i >= 0; i-- {
		a.Set(float64(i), float64(i))
	}
	if a.sparse != nil || len(a.Items) != 4001 {
		t.Fatalf("filled in backwards: sparse=%v len=%d", a.sparse != nil, len(a.Items))
	}
	for i, v := range a.Items {
		if v != float64(i) {
			t.Fatalf("a[%d] = %v", i, v)
		}
	}
	// Written at the end of the prefix: the prefix takes over what follows.
	b := NewArray(0.0)
	b.Set(5000, 7)
	b.Set(2, 2)
	b.Set(1, 1)
	if len(b.Items) != 3 || b.At(2) != 2 || b.At(5000) != 7 || b.Length() != 5001 {
		t.Fatalf("prefix %v len %v", b.Items, b.Length())
	}
}

func TestSparseArraySetLength(t *testing.T) {
	a := NewArray(1.0, 2.0, 3.0)
	a.Set(5000, 7)
	a.SetLength(4000)
	if a.Length() != 4000 || a.At(5000) != 0 {
		t.Fatal("truncate the sparse part")
	}
	a.SetLength(2)
	if a.sparse != nil || len(a.Items) != 2 {
		t.Fatal("truncate into the prefix")
	}
	a.SetLength(100000)
	if a.sparse == nil || a.Length() != 100000 {
		t.Fatal("extend far: sparse")
	}
	if got := a.Dense(); len(got) != 100000 || got[1] != 2 || got[2] != 0 {
		t.Fatal("dense after extend")
	}
}

// The point of it all: a write far past the end allocates one element.
func TestSparseArrayMemory(t *testing.T) {
	var ms0, ms1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&ms0)
	keep := make([]*Array[*sparseItem], 100)
	for i := range keep {
		keep[i] = NewArray[*sparseItem]()
		keep[i].Set(1_000_000, &sparseItem{i})
	}
	runtime.ReadMemStats(&ms1)
	if d := ms1.TotalAlloc - ms0.TotalAlloc; d > 1<<20 {
		t.Fatalf("100 sparse writes allocated %d bytes", d)
	}
	runtime.KeepAlive(keep)
}
