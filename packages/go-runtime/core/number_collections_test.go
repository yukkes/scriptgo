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

func TestNumericCollectionLiveOrder(t *testing.T) {
	m := NewNumberMap[float64]()
	for i := 0; i < 80; i++ {
		m.Set(float64(i), float64(i*10))
	}
	m.IterEnter()
	m.IterEnter()
	for i := 0; i < 79; i++ {
		m.Delete(float64(i))
	}
	m.Set(0, 5)
	m.IterExit()
	if m.IterCount() != 81 || m.IterLive(0) || m.IterKey(79) != 79 || m.IterValue(80) != 5 {
		t.Fatal("live nested cursor lost a survivor or the reinserted tail")
	}
	m.IterExit()
	if m.IterCount() != 2 || m.IterKey(0) != 79 || m.IterKey(1) != 0 {
		t.Fatal("compaction changed survivor order")
	}
	m.IterEnter()
	m.Clear()
	m.Set(math.Copysign(0, -1), 7)
	if m.IterLive(0) || m.IterLive(1) || m.IterCount() != 3 || math.Signbit(m.IterKey(2)) {
		t.Fatal("active cursor did not preserve clear's tombstones or normalized zero")
	}
	m.IterExit()
}
