package rt

import (
	"reflect"
	"testing"
	"unsafe"
)

func TestArrayStructSize(t *testing.T) {
	if sz := unsafe.Sizeof(Array[float64]{}); sz > 64 {
		t.Fatalf("Array[float64] size = %d, want <= 64", sz)
	}
}

func TestHoleBitsOperations(t *testing.T) {
	h := &holeBits{}
	h.markRange(0, 130)
	if h.count != 130 {
		t.Fatalf("count after markRange(0,130) = %d, want 130", h.count)
	}
	if !h.has(0) || !h.has(63) || !h.has(64) || !h.has(129) || h.has(130) {
		t.Fatal("markRange boundary check failed")
	}
	if h.clearRange(10, 120) {
		t.Fatal("clearRange(10,120) should leave holes")
	}
	if h.count != 20 {
		t.Fatalf("count after clearRange = %d, want 20", h.count)
	}
	if !h.has(9) || h.has(10) || h.has(119) || !h.has(120) {
		t.Fatal("clearRange boundary check failed")
	}
	if h.truncate(125) {
		t.Fatal("truncate(125) should leave 15 holes")
	}
	if h.count != 15 {
		t.Fatalf("count after truncate(125) = %d, want 15", h.count)
	}
	if !h.truncate(0) || h.count != 0 {
		t.Fatal("truncate(0) should clear all holes")
	}
	// Small arrays (<= 64) use inline w0 without allocating words.
	sm := ArrayWithLen[float64](64)
	if sm.holes == nil || sm.holes.words != nil || sm.holes.count != 64 || !sm.holes.has(0) || !sm.holes.has(63) {
		t.Fatalf("small ArrayWithLen(64): %+v", sm.holes)
	}
	sm.Set(63, 1)
	if sm.holes.count != 63 || sm.holes.has(63) || !sm.holes.has(62) {
		t.Fatalf("after Set(63): %+v", sm.holes)
	}
	// Boundary around 64..65
	h2 := &holeBits{}
	h2.markRange(60, 68)
	if h2.count != 8 || !h2.has(60) || !h2.has(63) || !h2.has(64) || !h2.has(67) || h2.has(68) {
		t.Fatalf("markRange(60,68): %+v", h2)
	}
	if h2.clearRange(62, 66) || h2.count != 4 || h2.has(63) || h2.has(64) || !h2.has(61) || !h2.has(66) {
		t.Fatalf("clearRange(62,66): %+v", h2)
	}
	if h2.truncate(64) || h2.words != nil || h2.count != 2 {
		t.Fatalf("truncate(64): %+v", h2)
	}
}

func TestNumberArrayHoles(t *testing.T) {
	a := NewArray[float64]()
	a.Set(3, 7)
	if a.holes == nil || a.holes.count != 3 {
		t.Fatalf("holes = %+v, want count 3", a.holes)
	}
	if a.AtValue(1) != Undefined || a.AtOpt(1).Ok || ArrayElem(a, 1) != Undefined || arrayAtDyn(a, 1) != Undefined {
		t.Fatal("hole should read as undefined")
	}
	if a.AtValue(3) != float64(7) || !a.AtOpt(3).Ok || ArrayElem(a, 3) != float64(7) {
		t.Fatal("set element should read as 7")
	}
	if got := a.Join(","); got != ",,,7" {
		t.Fatalf("join = %q, want %q", got, ",,,7")
	}
	if got := JSONStringify(a); got != "[null,null,null,7]" {
		t.Fatalf("JSON.stringify = %s, want [null,null,null,7]", got)
	}
	if ks := ObjectKeys(a).Items; !reflect.DeepEqual(ks, []string{"3"}) {
		t.Fatalf("Object.keys = %v, want [3]", ks)
	}
	if HasProp(a, "1") || !HasProp(a, "3") || !HasProp(a, "length") {
		t.Fatal("in operator mismatch")
	}
	if ObjectHasOwn(a, "1") || !ObjectHasOwn(a, "3") {
		t.Fatal("Object.hasOwn mismatch")
	}
	if a.IndexOf(0) != -1 || a.IndexOf(7) != 3 {
		t.Fatalf("indexOf: 0->%v 7->%v", a.IndexOf(0), a.IndexOf(7))
	}
	if a.Includes(0) || !a.Includes(7) {
		t.Fatalf("includes: 0->%v 7->%v", a.Includes(0), a.Includes(7))
	}
	if got := Inspect(a); got != "[ <3 empty items>, 7 ]" {
		t.Fatalf("Inspect = %q, want %q", got, "[ <3 empty items>, 7 ]")
	}

	var visited []float64
	a.ForEach(func(v, i float64) { visited = append(visited, i, v) })
	if !reflect.DeepEqual(visited, []float64{3, 7}) {
		t.Fatalf("forEach visited %v, want [3 7]", visited)
	}
	if f := a.Filter(func(v, i float64) bool { return true }); !reflect.DeepEqual(f.Items, []float64{7}) {
		t.Fatalf("filter = %v, want [7]", f.Items)
	}
	if a.Some(func(v, i float64) bool { return v == 0 }) || !a.Some(func(v, i float64) bool { return v == 7 }) {
		t.Fatal("some mismatch")
	}
	if !a.Every(func(v, i float64) bool { return v > 0 }) {
		t.Fatal("every mismatch")
	}
	if sum := Reduce(a, func(acc, v, i float64) float64 { return acc + v + i }, 0.0); sum != 10 {
		t.Fatalf("reduce = %v, want 10", sum)
	}
	mapped := Map(a, func(v, i float64) float64 { return v * 2 })
	if Inspect(mapped) != "[ <3 empty items>, 14 ]" {
		t.Fatalf("map inspect = %q", Inspect(mapped))
	}
	if !reflect.DeepEqual(ObjectKeys(mapped).Items, []string{"3"}) {
		t.Fatalf("map keys = %v", ObjectKeys(mapped).Items)
	}

	// Filling all holes drops the holeBits pointer back to nil.
	a.Set(0, 1)
	a.Set(1, 2)
	a.Set(2, 3)
	if a.holes != nil {
		t.Fatalf("holes should be nil after filling, got %+v", a.holes)
	}

	// ToValueArray preserves undefined & holes.
	b := NewArray[float64]()
	b.Set(2, 9)
	vb := ToValueArray(b)
	if vb.AtValue(0) != Undefined || vb.AtValue(2) != float64(9) || Inspect(vb) != "[ <2 empty items>, 9 ]" {
		t.Fatalf("ToValueArray: %q", Inspect(vb))
	}

	// Dense -> sparse -> densify preserves holes accurately.
	c := NewArray[float64]()
	c.Set(2000, 42)
	if Inspect(c) != "[ <2000 empty items>, 42 ]" {
		t.Fatalf("sparse inspect = %q", Inspect(c))
	}
	if ks := ObjectKeys(c).Items; !reflect.DeepEqual(ks, []string{"2000"}) {
		t.Fatalf("sparse keys = %v", ks)
	}
	if HasProp(c, "5") || !HasProp(c, "2000") {
		t.Fatal("sparse in operator mismatch")
	}
	c.Dense()
	if c.holes == nil || c.holes.count != 2000 || c.AtValue(5) != Undefined || c.AtValue(2000) != float64(42) {
		t.Fatalf("densified holes mismatch: count=%v", c.holes)
	}
	if c.IndexOf(0) != -1 || c.IndexOf(42) != 2000 || ArrayLastIndexOf(c, 0) != -1 || ArrayLastIndexOf(c, 42) != 2000 {
		t.Fatal("densified indexOf/lastIndexOf mismatch")
	}
}
