package core

import (
	"math"
	"testing"
)

func TestNumericCollectionsSameValueZero(t *testing.T) {
	m := NewNumberMap[float64]()
	otherNaN := math.Float64frombits(0x7ff8000000000001)
	m.Set(math.NaN(), 7).Set(otherNaN, 9).Set(math.Copysign(0, -1), 12)
	if value, ok := m.Get(math.NaN()); !ok || value != 9 || m.Size() != 2 || !m.Delete(0) {
		t.Fatal("Map lost NaN or signed-zero identity")
	}
	if m.Delete(math.Copysign(0, -1)) || m.Has(0) {
		t.Fatal("Map retained a deleted signed-zero key")
	}
	m.Clear()
	if m.Size() != 0 {
		t.Fatal("Map.clear did not empty the map")
	}
	s := NewNumberSet().Add(math.NaN()).Add(otherNaN).Add(0).Add(math.Copysign(0, -1))
	if s.Size() != 2 || !s.Has(otherNaN) || !s.Delete(math.Copysign(0, -1)) || s.Has(0) {
		t.Fatal("Set lost its SameValueZero normalization")
	}
	s.Clear()
	if s.Size() != 0 {
		t.Fatal("Set.clear did not empty the set")
	}
}
